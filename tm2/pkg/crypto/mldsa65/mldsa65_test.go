package mldsa65_test

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/mldsa65"
)

func TestSignAndVerify(t *testing.T) {
	t.Parallel()

	privKey := mldsa65.GenPrivKey()
	pubKey := privKey.PubKey()

	msg := crypto.CRandBytes(128)
	sig, err := privKey.Sign(msg)
	require.NoError(t, err)
	require.Len(t, sig, mldsa65.SignatureSize)
	require.Len(t, pubKey.(mldsa65.PubKeyMLDSA65), mldsa65.PubKeySize)

	assert.True(t, pubKey.VerifyBytes(msg, sig))

	// A flipped bit in the signature fails.
	badSig := bytes.Clone(sig)
	badSig[7] ^= 0x01
	assert.False(t, pubKey.VerifyBytes(msg, badSig))

	// A wrong length fails without reaching the verifier.
	assert.False(t, pubKey.VerifyBytes(msg, sig[:len(sig)-1]))
	assert.False(t, pubKey.VerifyBytes(msg, nil))

	// Another key does not verify it.
	assert.False(t, mldsa65.GenPrivKey().PubKey().VerifyBytes(msg, sig))
}

// TestGolden pins the key derivation, the public key encoding and the
// deterministic signature as circl v1.6.1 produces them. Every node must agree
// on them byte for byte, so a dependency bump that changes any of them fails
// here, not on a live chain. FIPS 204 conformance itself is circl's own test
// suite, not this one.
func TestGolden(t *testing.T) {
	t.Parallel()

	priv := mldsa65.GenPrivKeyFromSecret([]byte("secret_golden"))
	pub := priv.PubKey().(mldsa65.PubKeyMLDSA65)
	msg := []byte("msg_golden")
	sig, err := priv.Sign(msg)
	require.NoError(t, err)

	assert.Equal(t, "9ad5be6209c67cc0b0138d35ff76e0e4ee43348f9a3e353d495505f39d9a6149", hex.EncodeToString(crypto.Sha256(pub[:])))
	assert.Equal(t, "e0de59a7d686c399cd7ba8a16b295eb96368ef6f03ca232bf09520848f7116e6", hex.EncodeToString(crypto.Sha256(sig)))
	assert.Equal(t, "g1nt2mucsfce7vpvqn356l7ahqunhyxdy004g8xc", pub.Address().String())
	assert.True(t, pub.VerifyBytes(msg, sig))
	assert.False(t, pub.VerifyBytes([]byte("msg_other"), sig))
}

func TestAddressIsTruncatedSHA256(t *testing.T) {
	t.Parallel()

	pub := mldsa65.GenPrivKey().PubKey().(mldsa65.PubKeyMLDSA65)
	want := crypto.Sha256(pub[:])[:crypto.AddressSize]
	assert.Equal(t, want, pub.Address().Bytes())
}

func TestAminoRoundTripThroughInterface(t *testing.T) {
	t.Parallel()

	privKey := mldsa65.GenPrivKey()
	pubKey := privKey.PubKey()

	// Binary, Any-wrapped, through crypto.PubKey.
	var decodedPub crypto.PubKey
	require.NoError(t, amino.UnmarshalAny(pubKey.Bytes(), &decodedPub))
	require.IsType(t, mldsa65.PubKeyMLDSA65{}, decodedPub)
	assert.True(t, pubKey.Equals(decodedPub))

	// Binary, Any-wrapped, through crypto.PrivKey.
	var decodedPriv crypto.PrivKey
	require.NoError(t, amino.UnmarshalAny(privKey.Bytes(), &decodedPriv))
	assert.True(t, privKey.Equals(decodedPriv))

	// JSON through crypto.PubKey.
	bz, err := amino.MarshalJSONAny(pubKey)
	require.NoError(t, err)
	var jsonPub crypto.PubKey
	require.NoError(t, amino.UnmarshalJSON(bz, &jsonPub))
	assert.True(t, pubKey.Equals(jsonPub))

	// Bech32 string round trip.
	parsed, err := crypto.PubKeyFromBech32(pubKey.String())
	require.NoError(t, err)
	assert.True(t, pubKey.Equals(parsed))

	// The decoded key still verifies.
	msg := []byte("round trip")
	sig, err := privKey.Sign(msg)
	require.NoError(t, err)
	assert.True(t, decodedPub.VerifyBytes(msg, sig))
}
