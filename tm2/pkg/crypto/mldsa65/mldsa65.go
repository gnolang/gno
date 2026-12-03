package mldsa65

import (
	"bytes"
	"crypto/subtle"
	"io"

	"github.com/cloudflare/circl/sign/mldsa/mldsa65"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/tmhash"
)

const (
	// PubKeySize is the size of a packed ML-DSA-65 public key (FIPS 204).
	PubKeySize = mldsa65.PublicKeySize // 1952
	// SignatureSize is the size of an ML-DSA-65 signature (FIPS 204).
	SignatureSize = mldsa65.SignatureSize // 3309
	// SeedSize is the size of the seed a key pair is expanded from.
	SeedSize = mldsa65.SeedSize // 32
)

// -------------------------------------

var _ crypto.PrivKey = PrivKeyMLDSA65{}

// PrivKeyMLDSA65 implements crypto.PrivKey. It holds the 32-byte FIPS 204
// seed ξ rather than the 4032-byte expanded key: the key pair is a pure
// function of the seed, and the seed is the form FIPS 204 recommends storing.
type PrivKeyMLDSA65 [SeedSize]byte

func (privKey PrivKeyMLDSA65) expand() (*mldsa65.PublicKey, *mldsa65.PrivateKey) {
	seed := [SeedSize]byte(privKey)
	return mldsa65.NewKeyFromSeed(&seed)
}

// Bytes marshals the privkey using amino encoding w/ type information.
func (privKey PrivKeyMLDSA65) Bytes() []byte {
	return amino.MustMarshalAny(privKey)
}

// Sign produces a hedged ML-DSA-65 signature on msg, with an empty context
// string: circl mixes 32 bytes from crypto/rand into the per-signature seed,
// the FIPS 204 default. Two signatures of the same msg differ; compare the
// signed payload, never signature bytes. Verification is the same for hedged
// and deterministic signatures.
func (privKey PrivKeyMLDSA65) Sign(msg []byte) ([]byte, error) {
	_, sk := privKey.expand()
	sig := make([]byte, SignatureSize)
	if err := mldsa65.SignTo(sk, msg, nil, true, sig); err != nil {
		return nil, err
	}
	return sig, nil
}

// PubKey derives the public key from the seed.
func (privKey PrivKeyMLDSA65) PubKey() crypto.PubKey {
	pk, _ := privKey.expand()
	var buf [PubKeySize]byte
	pk.Pack(&buf)
	return PubKeyMLDSA65(buf)
}

// Equals runs in constant time.
func (privKey PrivKeyMLDSA65) Equals(other crypto.PrivKey) bool {
	otherKey, ok := other.(PrivKeyMLDSA65)
	return ok && subtle.ConstantTimeCompare(privKey[:], otherKey[:]) == 1
}

// GenPrivKey generates a new ML-DSA-65 private key from crypto.CReader().
func GenPrivKey() PrivKeyMLDSA65 {
	return genPrivKey(crypto.CReader())
}

func genPrivKey(rand io.Reader) PrivKeyMLDSA65 {
	var privKey PrivKeyMLDSA65
	if _, err := io.ReadFull(rand, privKey[:]); err != nil {
		panic(err)
	}
	return privKey
}

// SecretDomain prefixes the secret in GenPrivKeyFromSecret. ed25519 and
// secp256k1 both derive from SHA-256(secret) with no prefix, so without it
// the same secret would give the ML-DSA-65 key and the curve key of a hybrid
// account the same 32-byte seed: one leaked seed would then open both halves.
const SecretDomain = "gno.land/tm2/crypto/mldsa65/v1\x00" //nolint:gosec // G101 false positive: a public domain-separation tag, not a credential

// GenPrivKeyFromSecret uses SHA-256(SecretDomain || secret) as the seed. The
// domain keeps the result unrelated to the ed25519 and secp256k1 keys derived
// from the same secret, which a wallet deriving both halves of a hybrid key
// from one mnemonic relies on.
// NOTE: secret should be the output of a KDF like bcrypt,
// if it's derived from user input.
func GenPrivKeyFromSecret(secret []byte) PrivKeyMLDSA65 {
	buf := make([]byte, 0, len(SecretDomain)+len(secret))
	buf = append(append(buf, SecretDomain...), secret...)
	return PrivKeyMLDSA65(crypto.Sha256(buf))
}

// -------------------------------------

var _ crypto.PubKey = PubKeyMLDSA65{}

// PubKeyMLDSA65 implements crypto.PubKey for ML-DSA-65.
type PubKeyMLDSA65 [PubKeySize]byte

// Address is the SHA256-20 of the raw pubkey bytes, as for the other keys.
func (pubKey PubKeyMLDSA65) Address() crypto.Address {
	return crypto.MustAddressFromBytes(tmhash.SumTruncated(pubKey[:]))
}

// Bytes marshals the PubKey using amino encoding.
func (pubKey PubKeyMLDSA65) Bytes() []byte {
	return amino.MustMarshalAny(pubKey)
}

// VerifyBytes reports whether sig is a valid ML-DSA-65 signature of msg,
// with an empty context string, under pubKey.
func (pubKey PubKeyMLDSA65) VerifyBytes(msg []byte, sig []byte) bool {
	if len(sig) != SignatureSize {
		return false
	}
	var pk mldsa65.PublicKey
	buf := [PubKeySize]byte(pubKey)
	pk.Unpack(&buf)
	return mldsa65.Verify(&pk, msg, nil, sig)
}

func (pubKey PubKeyMLDSA65) String() string {
	return crypto.PubKeyToBech32(pubKey)
}

func (pubKey PubKeyMLDSA65) Equals(other crypto.PubKey) bool {
	otherKey, ok := other.(PubKeyMLDSA65)
	return ok && bytes.Equal(pubKey[:], otherKey[:])
}
