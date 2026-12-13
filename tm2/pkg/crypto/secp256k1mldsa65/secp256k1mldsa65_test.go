package secp256k1mldsa65_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/ecdsa"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/mldsa65"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1mldsa65"
)

func TestSizes(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 1985, secp256k1mldsa65.PubKeySize)
	assert.Equal(t, 3373, secp256k1mldsa65.SignatureSize)
	assert.Equal(t, 64, secp256k1mldsa65.PrivKeySize)
}

// A composite signature verifies only when both halves verify. Each row
// replaces one half of a good signature and says whether it must pass.
func TestVerifyRequiresBothHalves(t *testing.T) {
	t.Parallel()

	priv := secp256k1mldsa65.GenPrivKeyFromSecret([]byte("both"))
	pub := priv.PubKey().(secp256k1mldsa65.PubKeySecp256k1MLDSA65)
	msg := []byte("vote sign bytes")
	sig, err := priv.Sign(msg)
	require.NoError(t, err)
	require.Len(t, sig, secp256k1mldsa65.SignatureSize)

	secpSig, mlSig := sig[:secp256k1.SignatureSize], sig[secp256k1.SignatureSize:]

	// Halves produced by another composite key over the same message.
	other := secp256k1mldsa65.GenPrivKeyFromSecret([]byte("other"))
	otherSig, err := other.Sign(msg)
	require.NoError(t, err)
	otherSecp, otherML := otherSig[:secp256k1.SignatureSize], otherSig[secp256k1.SignatureSize:]

	flip := func(b []byte, i int) []byte {
		c := bytes.Clone(b)
		c[i] ^= 1
		return c
	}
	cat := func(a, b []byte) []byte { return append(bytes.Clone(a), b...) }

	tests := []struct {
		name string
		sig  []byte
		ok   bool
	}{
		{"both halves valid", sig, true},
		{"secp256k1 half only, ML-DSA-65 half zeroed", cat(secpSig, make([]byte, mldsa65.SignatureSize)), false},
		{"ML-DSA-65 half only, secp256k1 half zeroed", cat(make([]byte, secp256k1.SignatureSize), mlSig), false},
		{"secp256k1 half flipped", cat(flip(secpSig, 3), mlSig), false},
		{"ML-DSA-65 half flipped", cat(secpSig, flip(mlSig, 3)), false},
		{"secp256k1 half from another key", cat(otherSecp, mlSig), false},
		{"ML-DSA-65 half from another key", cat(secpSig, otherML), false},
		{"secp256k1 half alone", bytes.Clone(secpSig), false},
		{"ML-DSA-65 half alone", bytes.Clone(mlSig), false},
		{"one byte short", sig[:len(sig)-1], false},
		{"one byte long", cat(sig, []byte{0}), false},
		{"empty", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.ok, pub.VerifyBytes(msg, tt.sig))
		})
	}

	assert.False(t, pub.VerifyBytes([]byte("another message"), sig))
	assert.False(t, other.PubKey().VerifyBytes(msg, sig))
}

// Each half signs Domain || msg, so neither half is a signature of the bare
// message under its standalone component key: a composite signature cannot be
// stripped into a secp256k1 or ML-DSA-65 vote.
func TestHalvesAreDomainSeparated(t *testing.T) {
	t.Parallel()

	priv := secp256k1mldsa65.GenPrivKeyFromSecret([]byte("strip"))
	pub := priv.PubKey().(secp256k1mldsa65.PubKeySecp256k1MLDSA65)
	msg := []byte("vote sign bytes")
	sig, err := priv.Sign(msg)
	require.NoError(t, err)
	secpSig, mlSig := sig[:secp256k1.SignatureSize], sig[secp256k1.SignatureSize:]

	assert.False(t, pub.Secp256k1().VerifyBytes(msg, secpSig))
	assert.False(t, pub.MLDSA65().VerifyBytes(msg, mlSig))

	dm := append([]byte(secp256k1mldsa65.Domain), msg...)
	assert.True(t, pub.Secp256k1().VerifyBytes(dm, secpSig))
	assert.True(t, pub.MLDSA65().VerifyBytes(dm, mlSig))

	// A composite built from the halves of the keys a standalone signer holds
	// still has its own address, distinct from both halves.
	assert.NotEqual(t, pub.Address(), pub.Secp256k1().Address())
	assert.NotEqual(t, pub.Address(), pub.MLDSA65().Address())

	// GenPrivKeyFromSecret does not reuse the standalone secp256k1 derivation.
	assert.False(t, priv.Secp256k1().Equals(secp256k1.GenPrivKeySecp256k1([]byte("strip"))))
}

func TestKeyAssembly(t *testing.T) {
	t.Parallel()

	secp := secp256k1.GenPrivKey()
	ml := mldsa65.GenPrivKey()
	priv := secp256k1mldsa65.NewPrivKey(secp, ml)
	assert.True(t, priv.Secp256k1().Equals(secp))
	assert.True(t, priv.MLDSA65().Equals(ml))

	pub := priv.PubKey().(secp256k1mldsa65.PubKeySecp256k1MLDSA65)
	assert.True(t, pub.Secp256k1().Equals(secp.PubKey()))
	assert.True(t, pub.MLDSA65().Equals(ml.PubKey()))
	assert.Equal(t, secp256k1mldsa65.NewPubKey(secp.PubKey().(secp256k1.PubKeySecp256k1), ml.PubKey().(mldsa65.PubKeyMLDSA65)), pub)

	assert.True(t, priv.Equals(secp256k1mldsa65.NewPrivKey(secp, ml)))
	assert.False(t, priv.Equals(secp256k1mldsa65.GenPrivKey()))
	assert.False(t, priv.Equals(secp))
	assert.False(t, pub.Equals(secp.PubKey()))
}

// Keys round trip through amino as interfaces (how a validator key travels
// in genesis, valset entries and priv_validator_key.json) and through bech32.
func TestAminoRoundTrip(t *testing.T) {
	t.Parallel()

	priv := secp256k1mldsa65.GenPrivKeyFromSecret([]byte("amino"))
	pub := priv.PubKey()

	var gotPub crypto.PubKey
	require.NoError(t, amino.Unmarshal(amino.MustMarshalAny(pub), &gotPub))
	assert.True(t, pub.Equals(gotPub))
	assert.Equal(t, "/tm.PubKeySecp256k1MLDSA65", amino.GetTypeURL(pub))

	var gotPriv crypto.PrivKey
	require.NoError(t, amino.Unmarshal(amino.MustMarshalAny(priv), &gotPriv))
	assert.True(t, priv.Equals(gotPriv))

	js, err := amino.MarshalJSONAny(priv)
	require.NoError(t, err)
	var gotPrivJSON crypto.PrivKey
	require.NoError(t, amino.UnmarshalJSON(js, &gotPrivJSON))
	assert.True(t, priv.Equals(gotPrivJSON))

	fromBech, err := crypto.PubKeyFromBech32(pub.String())
	require.NoError(t, err)
	assert.True(t, pub.Equals(fromBech))
	assert.Equal(t, pub.Address(), fromBech.Address())
}

// The secp256k1 half is a plain ECDSA signature over SHA-256(Domain || msg),
// which is what a verifier without ML-DSA-65 (an Ethereum light client using
// ecrecover) checks on its own. As for a standalone secp256k1 key, only the
// low-S form is accepted: the high-S twin of a valid half is a valid ECDSA
// signature, and the composite refuses it, so a third party cannot restate a
// vote under different signature bytes.
func TestSecp256k1HalfIsStandardLowS(t *testing.T) {
	t.Parallel()

	priv := secp256k1mldsa65.GenPrivKeyFromSecret([]byte("low-s"))
	pub := priv.PubKey().(secp256k1mldsa65.PubKeySecp256k1MLDSA65)
	msg := []byte("vote sign bytes")
	sig, err := priv.Sign(msg)
	require.NoError(t, err)
	secpSig, mlSig := sig[:secp256k1.SignatureSize], sig[secp256k1.SignatureSize:]

	// Verify the half with btcec directly, with no tm2 code in between.
	digest := sha256.Sum256(append([]byte(secp256k1mldsa65.Domain), msg...))
	btcPub, err := btcec.ParsePubKey(pub[:secp256k1.PubKeySecp256k1Size])
	require.NoError(t, err)
	var r, s btcec.ModNScalar
	require.False(t, r.SetByteSlice(secpSig[:32]))
	require.False(t, s.SetByteSlice(secpSig[32:]))
	require.False(t, s.IsOverHalfOrder(), "signer must emit low S")
	require.True(t, ecdsa.NewSignature(&r, &s).Verify(digest[:], btcPub))

	// The high-S twin: valid ECDSA, refused by the composite.
	highS := new(btcec.ModNScalar).NegateVal(&s)
	require.True(t, ecdsa.NewSignature(&r, highS).Verify(digest[:], btcPub))
	hs := highS.Bytes()
	twin := append(append(bytes.Clone(secpSig[:32]), hs[:]...), mlSig...)
	require.Len(t, twin, secp256k1mldsa65.SignatureSize)
	assert.False(t, pub.VerifyBytes(msg, twin))
}

// TestGolden pins the derivation from a secret, the key layout and the
// address. Every node must agree on them byte for byte, and a change moves
// every validator address derived from a composite key.
func TestGolden(t *testing.T) {
	t.Parallel()

	priv := secp256k1mldsa65.GenPrivKeyFromSecret([]byte("secret_golden"))
	pub := priv.PubKey().(secp256k1mldsa65.PubKeySecp256k1MLDSA65)

	assert.Equal(t, "3467988aa8025278e1820bd7cf6fc09062c76d88f24d4b06696cf85bc44b9791", hex.EncodeToString(crypto.Sha256(priv[:])))
	assert.Equal(t, "bd4d89f74bd15f6f5477a93ce28200c3c8cf4a977928772c7b9ff831e701db15", hex.EncodeToString(crypto.Sha256(pub[:])))
	assert.Equal(t, "g1h4xcna6t690k74rh4y7w9qsqc0yv7j5hmtr2w9", pub.Address().String())
	assert.Equal(t, crypto.Sha256(pub[:])[:crypto.AddressSize], pub.Address().Bytes())

	// Both halves sign deterministically, so the signature is pinned too.
	sig, err := priv.Sign([]byte("msg_golden"))
	require.NoError(t, err)
	assert.Equal(t, "a50373aac5977a000061dd7b1683d838ae281414ca93ff1709affb42dfad7151", hex.EncodeToString(crypto.Sha256(sig)))
	assert.True(t, pub.VerifyBytes([]byte("msg_golden"), sig))
}
