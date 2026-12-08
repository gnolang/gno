package gnoland

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/mldsa65"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1mldsa65"
	"github.com/gnolang/gno/tm2/pkg/events"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/sdk/config"
)

var (
	ed25519ValType   = amino.GetTypeURL(ed25519.PubKeyEd25519{})
	compositeValType = amino.GetTypeURL(secp256k1mldsa65.PubKeySecp256k1MLDSA65{})
)

func valUpdate(pub crypto.PubKey, power int64) abci.ValidatorUpdate {
	return abci.ValidatorUpdate{Address: pub.Address(), PubKey: pub, Power: power}
}

func runEndBlockerAllowing(t *testing.T, mock *endBlockerParamsMock, allowed ...string) abci.ResponseEndBlock {
	t.Helper()
	eb := EndBlocker(mock, nil, nil, &mockEndBlockerApp{})
	ctx := sdk.Context{}.
		WithContext(context.Background()).
		WithConsensusParams(&abci.ConsensusParams{
			Validator: &abci.ValidatorParams{PubKeyTypeURLs: allowed},
		})
	return eb(ctx, abci.RequestEndBlock{})
}

// A validator re-keys its consensus key from ed25519 to the composite
// secp256k1 + ML-DSA-65 key through the existing valset:proposed path (the one
// valopers.UpdateSigningKey and r/gnops/valkeys.Activate end in): the
// proposal swaps the old entry for the new one, the EndBlocker emits the
// removal and the addition, and the chain accepts it only when its consensus
// params list the composite type. A standalone ML-DSA-65 key is refused.
func TestEndBlocker_RekeyValidatorToComposite(t *testing.T) {
	t.Parallel()

	oldKey := ed25519.GenPrivKeyFromSecret([]byte("rekey-old")).PubKey()
	composite := secp256k1mldsa65.GenPrivKeyFromSecret([]byte("rekey-new")).PubKey()
	standalone := mldsa65.GenPrivKeyFromSecret([]byte("rekey-new")).PubKey()
	others := []abci.ValidatorUpdate{
		valUpdate(ed25519.GenPrivKeyFromSecret([]byte("rekey-b")).PubKey(), 10),
		valUpdate(ed25519.GenPrivKeyFromSecret([]byte("rekey-c")).PubKey(), 10),
	}
	current := append([]abci.ValidatorUpdate{valUpdate(oldKey, 10)}, others...)

	tests := []struct {
		name     string
		newKey   crypto.PubKey
		allowed  []string
		accepted bool
	}{
		{"default allow-list refuses the composite", composite, []string{ed25519ValType}, false},
		{"allow-list with the composite accepts", composite, []string{ed25519ValType, compositeValType}, true},
		// No chain can list standalone ML-DSA-65: genesis and consensus param
		// updates both go through ValidateConsensusParams, which refuses it
		// (TestValidatorParamsComposite in tm2/pkg/bft/types).
		{"standalone ML-DSA-65 refused next to the composite", standalone, []string{ed25519ValType, compositeValType}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			proposed := append([]abci.ValidatorUpdate{valUpdate(tt.newKey, 10)}, others...)
			st := &valsetState{
				current:  serializeUpdates(current),
				proposed: serializeUpdates(proposed),
				dirty:    true,
			}
			res := runEndBlockerAllowing(t, newValsetMock(st), tt.allowed...)
			assert.False(t, st.dirty, "dirty must be cleared either way")

			if !tt.accepted {
				assert.Empty(t, res.ValidatorUpdates, "whole-reject emits nothing")
				assert.Empty(t, st.currentWrites, "current must not advance")
				return
			}

			byAddr := map[crypto.Address]abci.ValidatorUpdate{}
			for _, u := range res.ValidatorUpdates {
				byAddr[u.Address] = u
			}
			require.Len(t, byAddr, 2, "one removal, one addition")
			assert.Equal(t, int64(0), byAddr[oldKey.Address()].Power, "old ed25519 key removed")
			added := byAddr[tt.newKey.Address()]
			assert.Equal(t, int64(10), added.Power, "new composite key added")
			assert.True(t, tt.newKey.Equals(added.PubKey))

			require.Len(t, st.currentWrites, 1)
			assert.ElementsMatch(t, serializeUpdates(proposed), st.currentWrites[0])
		})
	}
}

// The valset:proposed write itself parses a 1985-byte composite key from its
// bech32 entry, so the re-key reaches the EndBlocker at all.
func TestParseValidatorUpdate_Composite(t *testing.T) {
	t.Parallel()

	pub := secp256k1mldsa65.GenPrivKeyFromSecret([]byte("parse")).PubKey()
	entries := serializeUpdates([]abci.ValidatorUpdate{valUpdate(pub, 7)})
	got, err := abci.ParseValidatorUpdates(entries)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.True(t, pub.Equals(got[0].PubKey))
	assert.Equal(t, pub.Address(), got[0].Address)
	assert.Equal(t, entries, abci.EncodeValidatorUpdates(got))
}

// A genesis may start with composite validators when it lists the type.
func TestInitChainer_GenesisValidatorComposite(t *testing.T) {
	t.Parallel()

	pub := secp256k1mldsa65.GenPrivKeyFromSecret([]byte("genesis")).PubKey()
	newReq := func(allowed ...string) abci.RequestInitChain {
		return abci.RequestInitChain{
			ChainID: "dev",
			ConsensusParams: &abci.ConsensusParams{
				Block:     defaultBlockParams(),
				Validator: &abci.ValidatorParams{PubKeyTypeURLs: allowed},
			},
			Validators: []abci.ValidatorUpdate{valUpdate(pub, 1)},
			AppState:   DefaultGenState(),
		}
	}
	newApp := func(t *testing.T) abci.Application {
		t.Helper()
		app, err := NewApp(t.TempDir(), NewTestGenesisAppConfig(), config.DefaultAppConfig(), events.NewEventSwitch(), log.NewNoopLogger(), 0)
		require.NoError(t, err)
		return app
	}

	t.Run("listed", func(t *testing.T) {
		t.Parallel()
		resp := newApp(t).InitChain(newReq(ed25519ValType, compositeValType))
		assert.True(t, resp.IsOK(), "resp is not OK: %v", resp)
	})

	t.Run("not listed aborts boot", func(t *testing.T) {
		t.Parallel()
		app := newApp(t)
		assert.Panics(t, func() { app.InitChain(newReq(ed25519ValType)) })
	})
}
