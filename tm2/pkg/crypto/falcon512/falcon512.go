package falcon512

import (
	"bytes"
	"crypto/subtle"
	"io"

	"github.com/pornin/go-fn-dsa/fndsa"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/tmhash"
)

const (
	// logn selects degree 512 (2^9), the FN-DSA-512 parameter set.
	logn = 9

	// PubKeySize is the size of an encoded FN-DSA-512 verifying key: a
	// 0x09 header byte and 512 coefficients of 14 bits.
	PubKeySize = 897
	// SignatureSize is the size of an FN-DSA-512 signature: a 0x39 header
	// byte, a 40-byte nonce and the compressed s2, padded to a fixed length.
	SignatureSize = 666
	// SeedSize is the size of the seed a key pair is expanded from.
	SeedSize = 32

	// derivationDomain separates GenPrivKeyFromSecret from the other key
	// types' helpers, so one secret never yields related ed25519 and
	// Falcon-512 seeds.
	derivationDomain = "gno.land/tm2/crypto/falcon512/v1"
)

// -------------------------------------

var _ crypto.PrivKey = PrivKeyFalcon512{}

// PrivKeyFalcon512 implements crypto.PrivKey. It holds the 32-byte seed the
// key pair is generated from rather than the 1281-byte expanded signing key:
// key generation is a pure function of the seed, and the seed keeps keyring
// entries small. Each use re-runs key generation, a few milliseconds.
type PrivKeyFalcon512 [SeedSize]byte

func (privKey PrivKeyFalcon512) expand() (skey, vkey []byte) {
	skey, vkey, err := fndsa.KeyGen(logn, bytes.NewReader(privKey[:]))
	if err != nil {
		// KeyGen fails only on a bad degree or a short reader; neither can
		// happen with a constant degree and a 32-byte seed.
		panic(err)
	}
	return skey, vkey
}

// Bytes marshals the privkey using amino encoding w/ type information.
func (privKey PrivKeyFalcon512) Bytes() []byte {
	return amino.MustMarshalAny(privKey)
}

// Sign produces a hedged FN-DSA-512 signature on msg: raw message (no
// pre-hash), empty context string, fresh randomness from crypto.CReader().
//
// Signing samples from a discrete Gaussian with floating-point arithmetic.
// It runs only in wallets and tests; the node only verifies, which is
// integer-only. See tm2/adr/pr6573_falcon512_library.md.
func (privKey PrivKeyFalcon512) Sign(msg []byte) ([]byte, error) {
	skey, _ := privKey.expand()
	return fndsa.Sign(crypto.CReader(), skey, fndsa.DOMAIN_NONE, 0, msg)
}

// PubKey derives the public key from the seed.
func (privKey PrivKeyFalcon512) PubKey() crypto.PubKey {
	_, vkey := privKey.expand()
	return PubKeyFalcon512(vkey)
}

// Equals runs in constant time.
func (privKey PrivKeyFalcon512) Equals(other crypto.PrivKey) bool {
	otherKey, ok := other.(PrivKeyFalcon512)
	return ok && subtle.ConstantTimeCompare(privKey[:], otherKey[:]) == 1
}

// GenPrivKey generates a new Falcon-512 private key from crypto.CReader().
func GenPrivKey() PrivKeyFalcon512 {
	return genPrivKey(crypto.CReader())
}

func genPrivKey(rand io.Reader) PrivKeyFalcon512 {
	var privKey PrivKeyFalcon512
	if _, err := io.ReadFull(rand, privKey[:]); err != nil {
		panic(err)
	}
	return privKey
}

// GenPrivKeyFromSecret derives the seed as SHA-256 of a fixed domain string
// followed by the secret. The domain keeps it apart from
// ed25519.GenPrivKeyFromSecret, which hashes the bare secret, so a hybrid
// account built from one secret does not get two keys from the same seed.
// NOTE: secret should be the output of a KDF like bcrypt,
// if it's derived from user input.
func GenPrivKeyFromSecret(secret []byte) PrivKeyFalcon512 {
	buf := make([]byte, 0, len(derivationDomain)+len(secret))
	buf = append(buf, derivationDomain...)
	buf = append(buf, secret...)
	return PrivKeyFalcon512(crypto.Sha256(buf))
}

// -------------------------------------

var _ crypto.PubKey = PubKeyFalcon512{}

// PubKeyFalcon512 implements crypto.PubKey for Falcon-512 (FN-DSA-512).
type PubKeyFalcon512 [PubKeySize]byte

// Address is the SHA256-20 of the raw pubkey bytes, as for the other keys.
func (pubKey PubKeyFalcon512) Address() crypto.Address {
	return crypto.MustAddressFromBytes(tmhash.SumTruncated(pubKey[:]))
}

// Bytes marshals the PubKey using amino encoding.
func (pubKey PubKeyFalcon512) Bytes() []byte {
	return amino.MustMarshalAny(pubKey)
}

// VerifyBytes reports whether sig is a valid FN-DSA-512 signature of the raw
// msg, with an empty context string, under pubKey. Verification uses integer
// arithmetic only. A malformed key or signature returns false.
func (pubKey PubKeyFalcon512) VerifyBytes(msg []byte, sig []byte) bool {
	if len(sig) != SignatureSize {
		return false
	}
	return fndsa.Verify(pubKey[:], fndsa.DOMAIN_NONE, 0, msg, sig)
}

func (pubKey PubKeyFalcon512) String() string {
	return crypto.PubKeyToBech32(pubKey)
}

func (pubKey PubKeyFalcon512) Equals(other crypto.PubKey) bool {
	otherKey, ok := other.(PubKeyFalcon512)
	return ok && bytes.Equal(pubKey[:], otherKey[:])
}
