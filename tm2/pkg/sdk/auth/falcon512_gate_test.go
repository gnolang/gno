package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/falcon512"
	"github.com/gnolang/gno/tm2/pkg/crypto/multisig"
	tu "github.com/gnolang/gno/tm2/pkg/sdk/testutils"
	"github.com/gnolang/gno/tm2/pkg/std"
)

// An Falcon-512 session key, alone or inside a multisig, is refused while
// falcon512_enabled is false: MsgCreateSession does not store it, and a session
// that already holds one (created while the switch was on) cannot sign.
// Once enabled, both work.
func TestFalcon512SessionKeyGate(t *testing.T) {
	t.Parallel()

	env, anteHandler, _, masterAddr := setupSessionEnv(t)
	ctx := env.ctx
	h := NewHandler(env.acck, env.gk)

	sessionPriv := falcon512.GenPrivKey()
	sessionPub := sessionPriv.PubKey()
	sessionAddr := sessionPub.Address()
	create := func(key crypto.PubKey) MsgCreateSession {
		return MsgCreateSession{
			Creator:    masterAddr,
			SessionKey: key,
			SpendLimit: sessionSpendLimit(),
		}
	}

	// Disabled: the handler refuses both shapes and stores nothing.
	hybrid := multisig.NewPubKeyMultisigThreshold(2, []crypto.PubKey{ed25519.GenPrivKey().PubKey(), sessionPub})
	for _, key := range []crypto.PubKey{sessionPub, hybrid} {
		msg := create(key)
		require.NoError(t, msg.ValidateBasic())
		res := h.Process(ctx, msg)
		require.False(t, res.IsOK())
		assert.IsType(t, std.InvalidPubKeyError{}, res.Error)
		assert.Nil(t, env.acck.GetSessionAccount(ctx, masterAddr, key.Address()))
	}

	// A session already holding an Falcon-512 key cannot sign while disabled.
	sa := createSessionDirect(t, env, masterAddr, sessionPub, 0)
	fee := std.NewFee(200000, std.NewCoin("atom", 150))
	msgs := []std.Msg{tu.NewTestMsg(masterAddr)}
	tx := tu.NewSessionTestTx(t, ctx.ChainID(), msgs, sessionPriv, sessionAddr, sa.GetAccountNumber(), 0, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.InvalidPubKeyError{})

	// Enabled, through the params store the handler reads and the snapshot
	// the ante handler reads.
	env.acck.prmk.SetBool(ctx, "p:falcon512_enabled", true)
	ctx = withFalcon512Enabled(ctx, true)
	checkValidTx(t, anteHandler, ctx, tx, false)

	res := h.Process(ctx, create(hybrid))
	require.True(t, res.IsOK(), res.Log)
	assert.NotNil(t, env.acck.GetSessionAccount(ctx, masterAddr, hybrid.Address()))
}
