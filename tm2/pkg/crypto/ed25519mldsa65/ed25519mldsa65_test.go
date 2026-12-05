package ed25519mldsa65_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519mldsa65"
	"github.com/gnolang/gno/tm2/pkg/crypto/mldsa65"
)

func TestSizes(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 1984, ed25519mldsa65.PubKeySize)
	assert.Equal(t, 3373, ed25519mldsa65.SignatureSize)
	assert.Equal(t, 96, ed25519mldsa65.PrivKeySize)
}

// A composite signature verifies only when both halves verify. Each row
// replaces one half of a good signature and says whether it must pass.
func TestVerifyRequiresBothHalves(t *testing.T) {
	t.Parallel()

	priv := ed25519mldsa65.GenPrivKeyFromSecret([]byte("both"))
	pub := priv.PubKey().(ed25519mldsa65.PubKeyEd25519MLDSA65)
	msg := []byte("vote sign bytes")
	sig, err := priv.Sign(msg)
	require.NoError(t, err)
	require.Len(t, sig, ed25519mldsa65.SignatureSize)

	edSig, mlSig := sig[:ed25519.SignatureSize], sig[ed25519.SignatureSize:]

	// Halves produced by another composite key over the same message.
	other := ed25519mldsa65.GenPrivKeyFromSecret([]byte("other"))
	otherSig, err := other.Sign(msg)
	require.NoError(t, err)
	otherEd, otherML := otherSig[:ed25519.SignatureSize], otherSig[ed25519.SignatureSize:]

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
		{"ed25519 half only, ML-DSA-65 half zeroed", cat(edSig, make([]byte, mldsa65.SignatureSize)), false},
		{"ML-DSA-65 half only, ed25519 half zeroed", cat(make([]byte, ed25519.SignatureSize), mlSig), false},
		{"ed25519 half flipped", cat(flip(edSig, 3), mlSig), false},
		{"ML-DSA-65 half flipped", cat(edSig, flip(mlSig, 3)), false},
		{"ed25519 half from another key", cat(otherEd, mlSig), false},
		{"ML-DSA-65 half from another key", cat(edSig, otherML), false},
		{"ed25519 half alone", bytes.Clone(edSig), false},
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
// stripped into an ed25519 or ML-DSA-65 vote.
func TestHalvesAreDomainSeparated(t *testing.T) {
	t.Parallel()

	priv := ed25519mldsa65.GenPrivKeyFromSecret([]byte("strip"))
	pub := priv.PubKey().(ed25519mldsa65.PubKeyEd25519MLDSA65)
	msg := []byte("vote sign bytes")
	sig, err := priv.Sign(msg)
	require.NoError(t, err)
	edSig, mlSig := sig[:ed25519.SignatureSize], sig[ed25519.SignatureSize:]

	assert.False(t, pub.Ed25519().VerifyBytes(msg, edSig))
	assert.False(t, pub.MLDSA65().VerifyBytes(msg, mlSig))

	dm := append([]byte(ed25519mldsa65.Domain), msg...)
	assert.True(t, pub.Ed25519().VerifyBytes(dm, edSig))
	assert.True(t, pub.MLDSA65().VerifyBytes(dm, mlSig))

	// A composite built from the halves of the keys a standalone signer holds
	// still has its own address, distinct from both halves.
	assert.NotEqual(t, pub.Address(), pub.Ed25519().Address())
	assert.NotEqual(t, pub.Address(), pub.MLDSA65().Address())

	// GenPrivKeyFromSecret does not reuse the standalone ed25519 derivation.
	assert.False(t, priv.Ed25519().Equals(ed25519.GenPrivKeyFromSecret([]byte("strip"))))
}

func TestKeyAssembly(t *testing.T) {
	t.Parallel()

	ed := ed25519.GenPrivKey()
	ml := mldsa65.GenPrivKey()
	priv := ed25519mldsa65.NewPrivKey(ed, ml)
	assert.True(t, priv.Ed25519().Equals(ed))
	assert.True(t, priv.MLDSA65().Equals(ml))

	pub := priv.PubKey().(ed25519mldsa65.PubKeyEd25519MLDSA65)
	assert.True(t, pub.Ed25519().Equals(ed.PubKey()))
	assert.True(t, pub.MLDSA65().Equals(ml.PubKey()))
	assert.Equal(t, ed25519mldsa65.NewPubKey(ed.PubKey().(ed25519.PubKeyEd25519), ml.PubKey().(mldsa65.PubKeyMLDSA65)), pub)

	assert.True(t, priv.Equals(ed25519mldsa65.NewPrivKey(ed, ml)))
	assert.False(t, priv.Equals(ed25519mldsa65.GenPrivKey()))
	assert.False(t, priv.Equals(ed))
	assert.False(t, pub.Equals(ed.PubKey()))
}

// Keys round trip through amino as interfaces (how a validator key travels
// in genesis, valset entries and priv_validator_key.json) and through bech32.
func TestAminoRoundTrip(t *testing.T) {
	t.Parallel()

	priv := ed25519mldsa65.GenPrivKeyFromSecret([]byte("amino"))
	pub := priv.PubKey()

	var gotPub crypto.PubKey
	require.NoError(t, amino.Unmarshal(amino.MustMarshalAny(pub), &gotPub))
	assert.True(t, pub.Equals(gotPub))
	assert.Equal(t, "/tm.PubKeyEd25519MLDSA65", amino.GetTypeURL(pub))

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
