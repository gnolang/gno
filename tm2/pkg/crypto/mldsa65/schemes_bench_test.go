package mldsa65_test

import (
	"testing"

	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/mldsa65"
	"github.com/gnolang/gno/tm2/pkg/crypto/multisig"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1mldsa65"
)

// scheme signs msg and returns the signature as it travels on the wire, with
// the public key that verifies it.
type scheme struct {
	name string
	pub  crypto.PubKey
	sign func(msg []byte) ([]byte, error)
}

func keyScheme(name string, priv crypto.PrivKey) scheme {
	return scheme{name: name, pub: priv.PubKey(), sign: priv.Sign}
}

// hybridScheme is the 2-of-2 threshold multisig of an ed25519 key and an
// ML-DSA-65 key: a signature is valid only when both halves are, which is the
// hybrid account shape #6537 recommends.
func hybridScheme() scheme {
	ed := ed25519.GenPrivKeyFromSecret([]byte("bench-hybrid"))
	pq := mldsa65.GenPrivKeyFromSecret([]byte("bench-hybrid"))
	keys := []crypto.PubKey{ed.PubKey(), pq.PubKey()}
	pub := multisig.NewPubKeyMultisigThreshold(2, keys)
	return scheme{
		name: "hybrid-ed25519+mldsa65",
		pub:  pub,
		sign: func(msg []byte) ([]byte, error) {
			ms := multisig.NewMultisig(2)
			for _, priv := range []crypto.PrivKey{ed, pq} {
				sig, err := priv.Sign(msg)
				if err != nil {
					return nil, err
				}
				if err := ms.AddSignatureFromPubKey(sig, priv.PubKey(), keys); err != nil {
					return nil, err
				}
			}
			return ms.Marshal(), nil
		},
	}
}

func schemes() []scheme {
	return []scheme{
		keyScheme("ed25519", ed25519.GenPrivKeyFromSecret([]byte("bench"))),
		keyScheme("secp256k1", secp256k1.GenPrivKeySecp256k1([]byte("bench"))),
		keyScheme("mldsa65", mldsa65.GenPrivKeyFromSecret([]byte("bench"))),
		keyScheme("secp256k1-mldsa65", secp256k1mldsa65.GenPrivKeyFromSecret([]byte("bench"))),
		hybridScheme(),
	}
}

// benchMsg is the size of a vote's sign bytes, the message a validator signs
// most often.
var benchMsg = func() []byte {
	msg := make([]byte, 128)
	for i := range msg {
		msg[i] = byte(i)
	}
	return msg
}()

// BenchmarkSchemeSign reports ns/op, B/op and allocs/op of one signature, and
// the signature and amino-encoded public key sizes as custom metrics.
func BenchmarkSchemeSign(b *testing.B) {
	for _, s := range schemes() {
		b.Run(s.name, func(b *testing.B) {
			sig, err := s.sign(benchMsg)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := s.sign(benchMsg); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(sig)), "sig_bytes")
			b.ReportMetric(float64(len(s.pub.Bytes())), "pubkey_bytes")
		})
	}
}

// BenchmarkSchemeVerify reports ns/op, B/op and allocs/op of one verification.
func BenchmarkSchemeVerify(b *testing.B) {
	for _, s := range schemes() {
		b.Run(s.name, func(b *testing.B) {
			sig, err := s.sign(benchMsg)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if !s.pub.VerifyBytes(benchMsg, sig) {
					b.Fatal("signature did not verify")
				}
			}
			b.ReportMetric(float64(len(sig)), "sig_bytes")
			b.ReportMetric(float64(len(s.pub.Bytes())), "pubkey_bytes")
		})
	}
}

// TestSchemesVerify keeps the benchmark inputs honest: every scheme's
// signature verifies, and a tampered one does not.
func TestSchemesVerify(t *testing.T) {
	t.Parallel()

	for _, s := range schemes() {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()

			sig, err := s.sign(benchMsg)
			if err != nil {
				t.Fatal(err)
			}
			if !s.pub.VerifyBytes(benchMsg, sig) {
				t.Fatal("signature did not verify")
			}
			bad := append([]byte(nil), benchMsg...)
			bad[0] ^= 1
			if s.pub.VerifyBytes(bad, sig) {
				t.Fatal("signature verified a different message")
			}
		})
	}
}
