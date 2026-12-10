package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/mldsa65"
	"github.com/gnolang/gno/tm2/pkg/crypto/multisig"
	tu "github.com/gnolang/gno/tm2/pkg/sdk/testutils"
	"github.com/gnolang/gno/tm2/pkg/std"
)

// MsgCreateSession applies the adoption rules to the session key: refused
// while mldsa65_enabled is false, refused standalone unless
// mldsa65_standalone_allowed, refused while verification is halted.
func TestMLDSA65SessionKeyAdoption(t *testing.T) {
	t.Parallel()

	ml := mldsa65.GenPrivKey().PubKey()
	hybrid := multisig.NewPubKeyMultisigThreshold(2, []crypto.PubKey{ed25519.GenPrivKey().PubKey(), mldsa65.GenPrivKey().PubKey()})
	loose := multisig.NewPubKeyMultisigThreshold(1, []crypto.PubKey{ed25519.GenPrivKey().PubKey(), mldsa65.GenPrivKey().PubKey()})

	type switches struct{ enabled, standalone, halted bool }
	tests := []struct {
		name string
		key  crypto.PubKey
		sw   switches
		ok   bool
	}{
		{"standalone, adoption off", ml, switches{}, false},
		{"hybrid, adoption off", hybrid, switches{}, false},
		{"standalone, hybrid-only", ml, switches{enabled: true}, false},
		{"1-of-2 curve or ml-dsa, hybrid-only", loose, switches{enabled: true}, false},
		{"hybrid, hybrid-only", hybrid, switches{enabled: true}, true},
		{"standalone, standalone allowed", ml, switches{enabled: true, standalone: true}, true},
		{"hybrid, halted", hybrid, switches{enabled: true, standalone: true, halted: true}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env, _, _, masterAddr := setupSessionEnv(t)
			ctx := env.ctx
			env.acck.prmk.SetBool(ctx, "p:mldsa65_enabled", tt.sw.enabled)
			env.acck.prmk.SetBool(ctx, "p:mldsa65_standalone_allowed", tt.sw.standalone)
			env.acck.prmk.SetBool(ctx, "p:mldsa65_verify_halted", tt.sw.halted)

			msg := MsgCreateSession{Creator: masterAddr, SessionKey: tt.key, SpendLimit: sessionSpendLimit()}
			require.NoError(t, msg.ValidateBasic())
			res := NewHandler(env.acck, env.gk).Process(ctx, msg)
			if tt.ok {
				require.True(t, res.IsOK(), res.Log)
				assert.NotNil(t, env.acck.GetSessionAccount(ctx, masterAddr, tt.key.Address()))
			} else {
				require.False(t, res.IsOK())
				assert.IsType(t, std.InvalidPubKeyError{}, res.Error)
				assert.Nil(t, env.acck.GetSessionAccount(ctx, masterAddr, tt.key.Address()))
			}
		})
	}
}

// A session that already holds an ML-DSA-65 key keeps signing while adoption
// is paused and standalone keys are disallowed, so pausing strands no
// session. Only the verification stop refuses it.
func TestMLDSA65SessionKeyVerification(t *testing.T) {
	t.Parallel()

	env, anteHandler, _, masterAddr := setupSessionEnv(t)
	ctx := env.ctx

	sessionPriv := mldsa65.GenPrivKey()
	sessionPub := sessionPriv.PubKey()
	sa := createSessionDirect(t, env, masterAddr, sessionPub, 0)
	fee := std.NewFee(200000, std.NewCoin("atom", 150))
	msgs := []std.Msg{tu.NewTestMsg(masterAddr)}
	tx := func(seq uint64) std.Tx {
		return tu.NewSessionTestTx(t, ctx.ChainID(), msgs, sessionPriv, sessionPub.Address(), sa.GetAccountNumber(), seq, fee)
	}

	require.False(t, env.acck.GetParams(ctx).MLDSA65Enabled)
	checkValidTx(t, anteHandler, ctx, tx(0), false)

	halted := withAuthParams(ctx, func(p *Params) { p.MLDSA65VerifyHalted = true })
	checkInvalidTx(t, anteHandler, halted, tx(1), false, std.InvalidPubKeyError{})
}

// Registering the type in tm2/pkg/std changes how a node decodes a tx that
// carries an ML-DSA-65 key, even with every switch off: a binary without the
// registration fails to decode it (a decode error result), this one decodes it
// and the ante handler refuses it (an invalid pubkey result). The two results
// differ, so the results hash of a block holding such a tx differs across the
// two binaries. That is why shipping this needs a coordinated upgrade; see
// tm2/adr/pr6537_mldsa65_laws_relation.md.
func TestMLDSA65RegisteredTxDecodesThenRefused(t *testing.T) {
	t.Parallel()

	env := setupTestEnv()
	ctx := env.ctx
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())

	priv := mldsa65.GenPrivKey()
	addr := priv.PubKey().Address()
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	acc.SetCoins(tu.NewTestCoins())
	env.acck.SetAccount(ctx, acc)

	fee := std.NewFee(200000, std.NewCoin("atom", 150))
	tx := tu.NewTestTx(t, ctx.ChainID(), []std.Msg{tu.NewTestMsg(addr)}, []crypto.PrivKey{priv}, []uint64{0}, []uint64{0}, fee)
	bz, err := amino.Marshal(tx)
	require.NoError(t, err)

	var decoded std.Tx
	require.NoError(t, amino.Unmarshal(bz, &decoded))
	assert.IsType(t, mldsa65.PubKeyMLDSA65{}, decoded.Signatures[0].PubKey)
	checkInvalidTx(t, anteHandler, ctx, decoded, false, std.InvalidPubKeyError{})
}
