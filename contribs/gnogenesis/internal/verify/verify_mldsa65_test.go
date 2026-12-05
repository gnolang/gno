package verify

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoland"
	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/commands"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/mldsa65"
	"github.com/gnolang/gno/tm2/pkg/crypto/mock"
	"github.com/gnolang/gno/tm2/pkg/crypto/multisig"
	dbm "github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/sdk/auth"
	"github.com/gnolang/gno/tm2/pkg/sdk/bank"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/testutils"
	"github.com/stretchr/testify/require"
)

// mldsaSigner is a genesis tx signer: the public key bound to its account and
// a function producing the tx signature (a plain signature, or the amino
// encoding of a multisignature).
type mldsaSigner struct {
	pub  crypto.PubKey
	sign func(signBytes []byte) []byte
}

func mustSign(t *testing.T, priv crypto.PrivKey, msg []byte) []byte {
	t.Helper()
	sig, err := priv.Sign(msg)
	require.NoError(t, err)
	return sig
}

func newMultisigSigner(t *testing.T, k uint, privs []crypto.PrivKey, signing []int) mldsaSigner {
	t.Helper()

	pubs := make([]crypto.PubKey, len(privs))
	for i, p := range privs {
		pubs[i] = p.PubKey()
	}
	return mldsaSigner{
		pub: multisig.NewPubKeyMultisigThreshold(int(k), pubs),
		sign: func(signBytes []byte) []byte {
			ms := multisig.NewMultisig(len(privs))
			for _, i := range signing {
				require.NoError(t, ms.AddSignatureFromPubKey(mustSign(t, privs[i], signBytes), pubs[i], pubs))
			}
			return amino.MustMarshal(ms)
		},
	}
}

// TestGenesis_VerifyMLDSA65Adoption pins that `gnogenesis verify` judges a
// genesis tx signed by an ML-DSA-65 key as the node does: the auth params in
// the genesis state decide, through the ante handler's own adoption and halt
// rules. Every case is also run through the node's InitChainer with genesis
// signature verification on, the production default, and the two must agree.
func TestGenesis_VerifyMLDSA65Adoption(t *testing.T) {
	t.Parallel()

	type switches struct{ enabled, standalone, halted bool }

	var (
		off          = switches{}
		hybridOnly   = switches{enabled: true}
		standaloneOK = switches{enabled: true, standalone: true}
		halted       = switches{enabled: true, standalone: true, halted: true}
		haltedHybrid = switches{enabled: true, halted: true}
		standaloneNE = switches{standalone: true} // allowed, but adoption not enabled
	)

	// Keys are generated per case below: a signer is a struct of closures
	// over fresh keys, so cases never share an account.
	signers := []struct {
		name string
		gen  func(t *testing.T) mldsaSigner
		// ok reports whether the chain adopts and verifies this key under sw.
		ok func(sw switches) bool
	}{
		{
			name: "ed25519 control",
			gen: func(t *testing.T) mldsaSigner {
				t.Helper()
				k := ed25519.GenPrivKey()
				return mldsaSigner{pub: k.PubKey(), sign: func(b []byte) []byte { return mustSign(t, k, b) }}
			},
			ok: func(switches) bool { return true },
		},
		{
			name: "standalone ml-dsa-65",
			gen: func(t *testing.T) mldsaSigner {
				t.Helper()
				k := mldsa65.GenPrivKey()
				return mldsaSigner{pub: k.PubKey(), sign: func(b []byte) []byte { return mustSign(t, k, b) }}
			},
			ok: func(sw switches) bool { return sw.enabled && !sw.halted && sw.standalone },
		},
		{
			name: "hybrid 2-of-2 ed25519 + ml-dsa-65",
			gen: func(t *testing.T) mldsaSigner {
				t.Helper()
				return newMultisigSigner(t, 2, []crypto.PrivKey{ed25519.GenPrivKey(), mldsa65.GenPrivKey()}, []int{0, 1})
			},
			ok: func(sw switches) bool { return sw.enabled && !sw.halted },
		},
		{
			// Satisfiable by the ML-DSA-65 constituent alone, so not a hybrid.
			name: "1-of-2 ed25519 or ml-dsa-65, signed by ml-dsa-65",
			gen: func(t *testing.T) mldsaSigner {
				t.Helper()
				return newMultisigSigner(t, 1, []crypto.PrivKey{ed25519.GenPrivKey(), mldsa65.GenPrivKey()}, []int{1})
			},
			ok: func(sw switches) bool { return sw.enabled && !sw.halted && sw.standalone },
		},
	}

	params := []struct {
		name string
		sw   switches
	}{
		{"adoption off", off},
		{"adoption on, hybrid only", hybridOnly},
		{"adoption on, standalone allowed", standaloneOK},
		{"adoption on, standalone allowed, halted", halted},
		{"adoption on, hybrid only, halted", haltedHybrid},
		{"standalone allowed, adoption off", standaloneNE},
	}

	for _, s := range signers {
		for _, p := range params {
			t.Run(fmt.Sprintf("%s/%s", s.name, p.name), func(t *testing.T) {
				t.Parallel()

				const chainID = "mldsa-chain"

				signer := s.gen(t)
				addr := signer.pub.Address()

				tx := std.Tx{
					Msgs: []std.Msg{bank.MsgSend{
						FromAddress: addr,
						ToAddress:   addr,
						Amount:      std.NewCoins(std.NewCoin("ugnot", 10)),
					}},
					Fee: std.Fee{GasWanted: 1_000_000, GasFee: std.NewCoin("ugnot", 20)},
				}
				signBytes, err := tx.GetSignBytes(chainID, 0, 0)
				require.NoError(t, err)
				tx.Signatures = []std.Signature{{PubKey: signer.pub, Signature: signer.sign(signBytes)}}

				authState := auth.DefaultGenesisState()
				authState.Params.MLDSA65Enabled = p.sw.enabled
				authState.Params.MLDSA65StandaloneAllowed = p.sw.standalone
				authState.Params.MLDSA65VerifyHalted = p.sw.halted

				state := gnoland.DefaultGenState()
				state.Auth = authState
				state.Balances = []gnoland.Balance{{
					Address: addr,
					Amount:  std.NewCoins(std.NewCoin("ugnot", 10_000_000)),
				}}
				state.Txs = []gnoland.TxWithMetadata{{Tx: tx}}

				want := s.ok(p.sw)

				// The node: InitChainer, genesis signatures verified.
				opts := gnoland.TestAppOptions(dbm.NewMemDB())
				opts.SkipGenesisSigVerification = false
				opts.GenesisTxResultHandler = gnoland.NoopGenesisTxResultHandler
				app, err := gnoland.NewAppWithOptions(opts)
				require.NoError(t, err)
				resp := app.InitChain(abci.RequestInitChain{
					ChainID: chainID,
					Time:    time.Now(),
					ConsensusParams: &abci.ConsensusParams{
						Block:     &abci.BlockParams{MaxTxBytes: 1_000_000, MaxDataBytes: 1_000_000, MaxGas: 100_000_000, TimeIotaMS: 100},
						Validator: &abci.ValidatorParams{PubKeyTypeURLs: []string{}},
					},
					AppState: state,
				})
				require.Nil(t, resp.Error)
				require.Len(t, resp.TxResponses, 1)
				nodeOK := resp.TxResponses[0].Error == nil
				require.Equal(t, want, nodeOK,
					"node outcome differs from the rule table: %v", resp.TxResponses[0].Error)

				// The offline check, on the same genesis file.
				file, cleanup := testutils.NewTestFile(t)
				t.Cleanup(cleanup)
				vkey := mock.GenPrivKey().PubKey()
				g := &types.GenesisDoc{
					GenesisTime:     time.Now(),
					ChainID:         chainID,
					ConsensusParams: types.DefaultConsensusParams(),
					Validators:      []types.GenesisValidator{{Address: vkey.Address(), PubKey: vkey, Power: 1, Name: "v"}},
					AppState:        state,
				}
				require.NoError(t, g.SaveAs(file.Name()))

				verifyErr := NewVerifyCmd(commands.NewTestIO()).ParseAndRun(
					context.Background(), []string{"--genesis-path", file.Name()})

				require.Equal(t, nodeOK, verifyErr == nil,
					"gnogenesis verify and the node disagree: node ok=%t, verify error=%v",
					nodeOK, verifyErr)
			})
		}
	}
}
