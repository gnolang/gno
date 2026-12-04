package falcon512_test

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
	"github.com/gnolang/gno/tm2/pkg/crypto/falcon512"
)

func TestSignAndVerify(t *testing.T) {
	t.Parallel()

	privKey := falcon512.GenPrivKey()
	pubKey := privKey.PubKey()

	msg := crypto.CRandBytes(128)
	sig, err := privKey.Sign(msg)
	require.NoError(t, err)
	require.Len(t, sig, falcon512.SignatureSize)
	require.Len(t, pubKey.(falcon512.PubKeyFalcon512), falcon512.PubKeySize)

	assert.True(t, pubKey.VerifyBytes(msg, sig))

	// A flipped bit in the signature fails.
	badSig := bytes.Clone(sig)
	badSig[7] ^= 0x01
	assert.False(t, pubKey.VerifyBytes(msg, badSig))

	// A wrong length fails without reaching the verifier.
	assert.False(t, pubKey.VerifyBytes(msg, sig[:len(sig)-1]))
	assert.False(t, pubKey.VerifyBytes(msg, nil))

	// Another key does not verify it.
	assert.False(t, falcon512.GenPrivKey().PubKey().VerifyBytes(msg, sig))
}

// Signing is randomized: the same message signed twice under the same key
// gives different signature bytes, and both verify. Code must compare the
// signed payload, never the signature bytes.
func TestSignIsRandomized(t *testing.T) {
	t.Parallel()

	privKey := falcon512.GenPrivKeyFromSecret([]byte("secret_randomized"))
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
// signature encoding as go-fn-dsa v0.3.0 produces them. Signing is hedged, so
// the test pins one signature made once (testdata/golden_sig.hex) and checks
// that it still verifies: that is the property every node must agree on, so a
// dependency bump that changes the key encoding, the message representative
// or the verifier fails here, not on a live chain. FN-DSA conformance itself
// is go-fn-dsa's own test suite, not this one.
//
// Regenerate the signature with `go test -run Golden -args -update-golden`
// only on purpose: a changed file is a consensus change.
var updateGolden = flag.Bool("update-golden", false, "rewrite testdata/golden_sig.hex")

func TestGolden(t *testing.T) {
	t.Parallel()

	priv := falcon512.GenPrivKeyFromSecret([]byte("secret_golden"))
	pub := priv.PubKey().(falcon512.PubKeyFalcon512)
	msg := []byte("msg_golden")

	const sigFile = "testdata/golden_sig.hex"
	if *updateGolden {
		sig, err := priv.Sign(msg)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(sigFile, []byte(hex.EncodeToString(sig)+"\n"), 0o644))
	}
	bz, err := os.ReadFile(sigFile)
	require.NoError(t, err)
	sig, err := hex.DecodeString(strings.TrimSpace(string(bz)))
	require.NoError(t, err)
	require.Len(t, sig, falcon512.SignatureSize)

	assert.Equal(t, "31e76e6c89f197702b780d12c4e20a7f9b70bbb766e7b7919706cec39a796629", hex.EncodeToString(crypto.Sha256(pub[:])))
	assert.Equal(t, "g1x8nkumyf7xthq2mcp5fvfcs207dhpwahzhsjja", pub.Address().String())
	assert.Equal(t, byte(0x09), pub[0], "verifying key header, logn = 9")
	assert.Equal(t, byte(0x39), sig[0], "signature header, logn = 9")
	assert.True(t, pub.VerifyBytes(msg, sig))
	assert.False(t, pub.VerifyBytes([]byte("msg_other"), sig))

	// A fresh hedged signature differs from the pinned one and verifies too.
	fresh, err := priv.Sign(msg)
	require.NoError(t, err)
	assert.NotEqual(t, sig, fresh)
	assert.True(t, pub.VerifyBytes(msg, fresh))
}

// GenPrivKeyFromSecret is domain-separated: the same secret gives an
// ed25519 key and a Falcon-512 key that do not share a seed, so a hybrid
// account derived from one secret is not two keys from one seed.
func TestGenPrivKeyFromSecretDomainSeparated(t *testing.T) {
	t.Parallel()

	secret := []byte("one mnemonic-derived secret")
	edPriv := ed25519.GenPrivKeyFromSecret(secret)
	edSeed := edPriv[:32]
	fa := falcon512.GenPrivKeyFromSecret(secret)
	assert.NotEqual(t, edSeed, fa[:])
	assert.NotEqual(t, crypto.Sha256(secret), fa[:])
	// Deterministic for a given secret, different across secrets.
	assert.Equal(t, fa, falcon512.GenPrivKeyFromSecret(secret))
	assert.NotEqual(t, fa, falcon512.GenPrivKeyFromSecret([]byte("another secret")))
}

func TestAddressIsTruncatedSHA256(t *testing.T) {
	t.Parallel()

	pub := falcon512.GenPrivKey().PubKey().(falcon512.PubKeyFalcon512)
	want := crypto.Sha256(pub[:])[:crypto.AddressSize]
	assert.Equal(t, want, pub.Address().Bytes())
}

func TestAminoRoundTripThroughInterface(t *testing.T) {
	t.Parallel()

	privKey := falcon512.GenPrivKey()
	pubKey := privKey.PubKey()

	// Binary, Any-wrapped, through crypto.PubKey.
	var decodedPub crypto.PubKey
	require.NoError(t, amino.UnmarshalAny(pubKey.Bytes(), &decodedPub))
	require.IsType(t, falcon512.PubKeyFalcon512{}, decodedPub)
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
