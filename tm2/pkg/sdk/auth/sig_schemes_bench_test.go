package auth

import (
	"testing"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/mldsa65"
	"github.com/gnolang/gno/tm2/pkg/crypto/multisig"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	tu "github.com/gnolang/gno/tm2/pkg/sdk/testutils"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store"
)

// benchSigner signs a sign payload and returns the std.Signature a tx carries.
type benchSigner struct {
	name string
	pub  crypto.PubKey
	sign func(payload []byte) []byte
}

func keySigner(name string, priv crypto.PrivKey) benchSigner {
	return benchSigner{name, priv.PubKey(), func(p []byte) []byte {
		sig, err := priv.Sign(p)
		if err != nil {
			panic(err)
		}
		return sig
	}}
}

func hybridSigner() benchSigner {
	ed := ed25519.GenPrivKeyFromSecret([]byte("ante-hybrid"))
	pq := mldsa65.GenPrivKeyFromSecret([]byte("ante-hybrid"))
	keys := []crypto.PubKey{ed.PubKey(), pq.PubKey()}
	return benchSigner{"hybrid-ed25519+mldsa65", multisig.NewPubKeyMultisigThreshold(2, keys), func(p []byte) []byte {
		ms := multisig.NewMultisig(2)
		for _, priv := range []crypto.PrivKey{ed, pq} {
			sig, err := priv.Sign(p)
			if err != nil {
				panic(err)
			}
			if err := ms.AddSignatureFromPubKey(sig, priv.PubKey(), keys); err != nil {
				panic(err)
			}
		}
		return ms.Marshal()
	}}
}

// noSigGas charges no gas for signatures. Upstream's consumer refuses an
// ML-DSA-65 key, and #6537 is where its price is decided; this benchmark
// measures the CPU time that price has to cover, the same for every scheme.
func noSigGas(store.GasMeter, []byte, crypto.PubKey, Params) sdk.Result { return sdk.Result{} }

// BenchmarkAnteAccountTx runs the ante handler, in DeliverTx mode with
// signature verification, on a one-message, one-signer account tx for each
// signature scheme, and reports the tx's serialized size. The account already
// stores its public key, so this is the steady-state cost, not the first tx.
func BenchmarkAnteAccountTx(b *testing.B) {
	for _, s := range []benchSigner{
		keySigner("ed25519", ed25519.GenPrivKeyFromSecret([]byte("ante"))),
		keySigner("secp256k1", secp256k1.GenPrivKeySecp256k1([]byte("ante"))),
		keySigner("mldsa65", mldsa65.GenPrivKeyFromSecret([]byte("ante"))),
		hybridSigner(),
	} {
		b.Run(s.name, func(b *testing.B) {
			env := setupTestEnv()
			ctx := env.ctx
			ante := NewAnteHandler(env.acck, env.bankk, noSigGas, defaultAnteOptions())

			addr := s.pub.Address()
			acc := env.acck.NewAccountWithAddress(ctx, addr)
			acc.SetCoins(tu.NewTestCoins())
			if err := acc.SetPubKey(s.pub); err != nil {
				b.Fatal(err)
			}
			env.acck.SetAccount(ctx, acc)

			msgs := []std.Msg{tu.NewTestMsg(addr)}
			// The account write and an ML-DSA-65 tx's size charge each pass
			// tu.NewTestFee's 50000; the benchmark measures, it does not price.
			fee := std.NewFee(10_000_000, std.NewCoin("atom", 150))
			payload, err := std.GetSignaturePayload(std.SignDoc{
				ChainID:       ctx.ChainID(),
				AccountNumber: acc.GetAccountNumber(),
				Sequence:      acc.GetSequence(),
				Fee:           fee,
				Msgs:          msgs,
			})
			if err != nil {
				b.Fatal(err)
			}
			tx := std.NewTx(msgs, fee, []std.Signature{{PubKey: s.pub, Signature: s.sign(payload)}}, "")
			txBytes := amino.MustMarshal(tx)

			var gasUsed store.Gas
			b.ReportAllocs()
			for b.Loop() {
				cctx, _ := ctx.CacheContext()
				newCtx, res, abort := ante(cctx.WithTxBytes(txBytes), tx, false)
				if abort {
					b.Fatalf("ante refused the tx: %v", res.Log)
				}
				gasUsed = newCtx.GasMeter().GasConsumed()
			}
			b.ReportMetric(float64(len(txBytes)), "tx_bytes")
			// Gas the ante charged with no signature cost: the tx size
			// charge and the account reads, which scale with the scheme.
			b.ReportMetric(float64(gasUsed), "gas_no_sigcost")
		})
	}
}
