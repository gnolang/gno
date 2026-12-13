package mldsa65_test

import (
	"bytes"
	"encoding/hex"
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/mldsa65"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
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

// Signing is hedged: the same message signed twice under the same key gives
// different signature bytes, and both verify. Code must compare the signed
// payload, never the signature bytes.
func TestSignIsRandomized(t *testing.T) {
	t.Parallel()

	privKey := mldsa65.GenPrivKeyFromSecret([]byte("secret_randomized"))
	pubKey := privKey.PubKey()
	msg := []byte("same message")

	sig1, err := privKey.Sign(msg)
	require.NoError(t, err)
	sig2, err := privKey.Sign(msg)
	require.NoError(t, err)

	assert.NotEqual(t, sig1, sig2)
	assert.True(t, pubKey.VerifyBytes(msg, sig1))
	assert.True(t, pubKey.VerifyBytes(msg, sig2))
}

// TestGolden pins the key derivation, the public key encoding and the
// signature encoding as circl v1.6.1 produces them. Signing is hedged, so the
// test pins one signature made once (testdata/golden_sig.hex, the FIPS 204
// deterministic variant's output for this key and message) and checks that it
// still verifies: that is the property every node must agree on, so a
// dependency bump that changes the key encoding, the message representative
// or the verifier fails here, not on a live chain. FIPS 204 conformance itself
// is circl's own test suite, not this one.
//
// Regenerate the signature with `go test -run Golden -args -update-golden`
// only on purpose: a changed file is a consensus change.
var updateGolden = flag.Bool("update-golden", false, "rewrite testdata/golden_sig.hex")

func TestGolden(t *testing.T) {
	t.Parallel()

	// A fixed seed, not GenPrivKeyFromSecret, so this pins circl alone;
	// TestGenPrivKeyFromSecretDomain pins the derivation.
	priv := mldsa65.PrivKeyMLDSA65(crypto.Sha256([]byte("secret_golden")))
	pub := priv.PubKey().(mldsa65.PubKeyMLDSA65)
	msg := []byte("msg_golden")

	const sigFile = "testdata/golden_sig.hex"
	if *updateGolden {
		sig, err := priv.Sign(msg)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(sigFile, []byte(hex.EncodeToString(sig)+"\n"), 0o600))
	}
	bz, err := os.ReadFile(sigFile)
	require.NoError(t, err)
	sig, err := hex.DecodeString(strings.TrimSpace(string(bz)))
	require.NoError(t, err)
	require.Len(t, sig, mldsa65.SignatureSize)

	assert.Equal(t, "9ad5be6209c67cc0b0138d35ff76e0e4ee43348f9a3e353d495505f39d9a6149", hex.EncodeToString(crypto.Sha256(pub[:])))
	assert.Equal(t, "e0de59a7d686c399cd7ba8a16b295eb96368ef6f03ca232bf09520848f7116e6", hex.EncodeToString(crypto.Sha256(sig)))
	assert.Equal(t, "g1nt2mucsfce7vpvqn356l7ahqunhyxdy004g8xc", pub.Address().String())
	assert.True(t, pub.VerifyBytes(msg, sig))
	assert.False(t, pub.VerifyBytes([]byte("msg_other"), sig))

	// A fresh hedged signature differs from the pinned one and verifies too.
	fresh, err := priv.Sign(msg)
	require.NoError(t, err)
	assert.NotEqual(t, sig, fresh)
	assert.True(t, pub.VerifyBytes(msg, fresh))
}

// The same secret must not give the ML-DSA-65 key the seed of the ed25519 or
// secp256k1 key derived from it: both of those use SHA-256(secret), so a
// hybrid account whose two halves come from one mnemonic would otherwise
// fall with a single leaked seed.
func TestGenPrivKeyFromSecretDomain(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		secret []byte
	}{
		{"empty", nil},
		{"short", []byte("secret_golden")},
		{"bip39 seed sized", bytes.Repeat([]byte{0x42}, 64)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			seed := mldsa65.GenPrivKeyFromSecret(tt.secret)
			plain := crypto.Sha256(tt.secret)
			edKey := ed25519.GenPrivKeyFromSecret(tt.secret)
			secpKey := secp256k1.GenPrivKeySecp256k1(tt.secret)

			assert.NotEqual(t, plain, seed[:], "seed is undomained SHA-256(secret)")
			assert.NotEqual(t, edKey[:32], seed[:], "seed equals the ed25519 seed")
			assert.NotEqual(t, secpKey[:], seed[:], "seed equals the secp256k1 key")
			assert.Equal(t, crypto.Sha256(append([]byte(mldsa65.SecretDomain), tt.secret...)), seed[:])
		})
	}

	// Pin the derivation: a change here moves every key a wallet derived.
	assert.Equal(t, "g1lqezkqt7du6sa3pl76xhmnwzj22l6t42rgkkcv",
		mldsa65.GenPrivKeyFromSecret([]byte("secret_golden")).PubKey().Address().String())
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
