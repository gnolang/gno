package secp256k1mldsa65

import (
	"bytes"
	"crypto/subtle"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/mldsa65"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	"github.com/gnolang/gno/tm2/pkg/crypto/tmhash"
)

const (
	// PubKeySize is the compressed secp256k1 public key followed by the
	// ML-DSA-65 one.
	PubKeySize = secp256k1.PubKeySecp256k1Size + mldsa65.PubKeySize // 33 + 1952 = 1985
	// SignatureSize is the secp256k1 signature followed by the ML-DSA-65 one.
	SignatureSize = secp256k1.SignatureSize + mldsa65.SignatureSize // 64 + 3309 = 3373
	// PrivKeySize is the secp256k1 private key followed by the ML-DSA-65 seed.
	PrivKeySize = secp256k1.PrivKeySecp256k1Size + mldsa65.SeedSize // 32 + 32 = 64
)

// Domain prefixes the message each component signs. Neither half of a
// composite signature is a valid signature of the bare message under its
// component key, so a composite signature cannot be stripped down to a
// secp256k1 or an ML-DSA-65 signature that a standalone key would accept.
const Domain = "gno.land/tm2/crypto/secp256k1mldsa65/v1\x00"

func domainMsg(msg []byte) []byte {
	return append([]byte(Domain), msg...)
}

// -------------------------------------

var _ crypto.PrivKey = PrivKeySecp256k1MLDSA65{}

// PrivKeySecp256k1MLDSA65 is the 32-byte secp256k1 private key followed by
// the 32-byte ML-DSA-65 seed.
type PrivKeySecp256k1MLDSA65 [PrivKeySize]byte

// NewPrivKey assembles a composite private key from its two halves.
func NewPrivKey(secp secp256k1.PrivKeySecp256k1, ml mldsa65.PrivKeyMLDSA65) PrivKeySecp256k1MLDSA65 {
	var k PrivKeySecp256k1MLDSA65
	copy(k[:secp256k1.PrivKeySecp256k1Size], secp[:])
	copy(k[secp256k1.PrivKeySecp256k1Size:], ml[:])
	return k
}

// Secp256k1 returns the classical half.
func (privKey PrivKeySecp256k1MLDSA65) Secp256k1() secp256k1.PrivKeySecp256k1 {
	return secp256k1.PrivKeySecp256k1(privKey[:secp256k1.PrivKeySecp256k1Size])
}

// MLDSA65 returns the post-quantum half.
func (privKey PrivKeySecp256k1MLDSA65) MLDSA65() mldsa65.PrivKeyMLDSA65 {
	return mldsa65.PrivKeyMLDSA65(privKey[secp256k1.PrivKeySecp256k1Size:])
}

// Bytes marshals the privkey using amino encoding w/ type information.
func (privKey PrivKeySecp256k1MLDSA65) Bytes() []byte {
	return amino.MustMarshalAny(privKey)
}

// Sign signs Domain || msg with both halves and returns the secp256k1
// signature followed by the ML-DSA-65 signature.
func (privKey PrivKeySecp256k1MLDSA65) Sign(msg []byte) ([]byte, error) {
	m := domainMsg(msg)
	secpSig, err := privKey.Secp256k1().Sign(m)
	if err != nil {
		return nil, err
	}
	mlSig, err := privKey.MLDSA65().Sign(m)
	if err != nil {
		return nil, err
	}
	sig := make([]byte, 0, SignatureSize)
	return append(append(sig, secpSig...), mlSig...), nil
}

// PubKey derives the composite public key.
func (privKey PrivKeySecp256k1MLDSA65) PubKey() crypto.PubKey {
	return NewPubKey(
		privKey.Secp256k1().PubKey().(secp256k1.PubKeySecp256k1),
		privKey.MLDSA65().PubKey().(mldsa65.PubKeyMLDSA65),
	)
}

// Equals runs in constant time.
func (privKey PrivKeySecp256k1MLDSA65) Equals(other crypto.PrivKey) bool {
	otherKey, ok := other.(PrivKeySecp256k1MLDSA65)
	return ok && subtle.ConstantTimeCompare(privKey[:], otherKey[:]) == 1
}

// GenPrivKey generates both halves independently from crypto.CReader().
func GenPrivKey() PrivKeySecp256k1MLDSA65 {
	return NewPrivKey(secp256k1.GenPrivKey(), mldsa65.GenPrivKey())
}

// GenPrivKeyFromSecret derives both halves from Domain || secret, so the
// secp256k1 half differs from secp256k1.GenPrivKeySecp256k1(secret).
// NOTE: secret should be the output of a KDF like bcrypt,
// if it's derived from user input.
func GenPrivKeyFromSecret(secret []byte) PrivKeySecp256k1MLDSA65 {
	s := domainMsg(secret)
	return NewPrivKey(secp256k1.GenPrivKeySecp256k1(s), mldsa65.GenPrivKeyFromSecret(s))
}

// -------------------------------------

var _ crypto.PubKey = PubKeySecp256k1MLDSA65{}

// PubKeySecp256k1MLDSA65 is the 33-byte compressed secp256k1 public key
// followed by the 1952-byte ML-DSA-65 public key. It is one key with one
// address: a signature is valid only if both component signatures verify.
type PubKeySecp256k1MLDSA65 [PubKeySize]byte

// NewPubKey assembles a composite public key from its two halves.
func NewPubKey(secp secp256k1.PubKeySecp256k1, ml mldsa65.PubKeyMLDSA65) PubKeySecp256k1MLDSA65 {
	var k PubKeySecp256k1MLDSA65
	copy(k[:secp256k1.PubKeySecp256k1Size], secp[:])
	copy(k[secp256k1.PubKeySecp256k1Size:], ml[:])
	return k
}

// Secp256k1 returns the classical half.
func (pubKey PubKeySecp256k1MLDSA65) Secp256k1() secp256k1.PubKeySecp256k1 {
	return secp256k1.PubKeySecp256k1(pubKey[:secp256k1.PubKeySecp256k1Size])
}

// MLDSA65 returns the post-quantum half.
func (pubKey PubKeySecp256k1MLDSA65) MLDSA65() mldsa65.PubKeyMLDSA65 {
	return mldsa65.PubKeyMLDSA65(pubKey[secp256k1.PubKeySecp256k1Size:])
}

// Address is the SHA256-20 of the raw composite pubkey bytes. It commits to
// both halves, so it differs from the address of the secp256k1 half alone.
func (pubKey PubKeySecp256k1MLDSA65) Address() crypto.Address {
	return crypto.MustAddressFromBytes(tmhash.SumTruncated(pubKey[:]))
}

// Bytes marshals the PubKey using amino encoding.
func (pubKey PubKeySecp256k1MLDSA65) Bytes() []byte {
	return amino.MustMarshalAny(pubKey)
}

// VerifyBytes reports whether sig is exactly SignatureSize bytes and BOTH the
// secp256k1 and the ML-DSA-65 halves verify Domain || msg. Both are always
// checked, so the time taken does not tell which half failed. The secp256k1
// half must be in low-S form, as for a standalone secp256k1 key.
func (pubKey PubKeySecp256k1MLDSA65) VerifyBytes(msg []byte, sig []byte) bool {
	if len(sig) != SignatureSize {
		return false
	}
	m := domainMsg(msg)
	secpOK := pubKey.Secp256k1().VerifyBytes(m, sig[:secp256k1.SignatureSize])
	mlOK := pubKey.MLDSA65().VerifyBytes(m, sig[secp256k1.SignatureSize:])
	return secpOK && mlOK
}

func (pubKey PubKeySecp256k1MLDSA65) String() string {
	return crypto.PubKeyToBech32(pubKey)
}

func (pubKey PubKeySecp256k1MLDSA65) Equals(other crypto.PubKey) bool {
	otherKey, ok := other.(PubKeySecp256k1MLDSA65)
	return ok && bytes.Equal(pubKey[:], otherKey[:])
}
