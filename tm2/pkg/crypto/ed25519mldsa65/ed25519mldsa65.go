package ed25519mldsa65

import (
	"bytes"
	"crypto/subtle"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/mldsa65"
	"github.com/gnolang/gno/tm2/pkg/crypto/tmhash"
)

const (
	// PubKeySize is the ed25519 public key followed by the ML-DSA-65 one.
	PubKeySize = ed25519.PubKeyEd25519Size + mldsa65.PubKeySize // 32 + 1952 = 1984
	// SignatureSize is the ed25519 signature followed by the ML-DSA-65 one.
	SignatureSize = ed25519.SignatureSize + mldsa65.SignatureSize // 64 + 3309 = 3373
	// PrivKeySize is the ed25519 private key followed by the ML-DSA-65 seed.
	PrivKeySize = 64 + mldsa65.SeedSize // 96
)

// Domain prefixes the message each component signs. Neither half of a
// composite signature is a valid signature of the bare message under its
// component key, so a composite signature cannot be stripped down to an
// ed25519 or an ML-DSA-65 signature that a standalone key would accept.
const Domain = "gno.land/tm2/crypto/ed25519mldsa65/v1\x00"

func domainMsg(msg []byte) []byte {
	buf := make([]byte, 0, len(Domain)+len(msg))
	return append(append(buf, Domain...), msg...)
}

// -------------------------------------

var _ crypto.PrivKey = PrivKeyEd25519MLDSA65{}

// PrivKeyEd25519MLDSA65 is the 64-byte ed25519 private key followed by the
// 32-byte ML-DSA-65 seed.
type PrivKeyEd25519MLDSA65 [PrivKeySize]byte

// NewPrivKey assembles a composite private key from its two halves.
func NewPrivKey(ed ed25519.PrivKeyEd25519, ml mldsa65.PrivKeyMLDSA65) PrivKeyEd25519MLDSA65 {
	var k PrivKeyEd25519MLDSA65
	copy(k[:64], ed[:])
	copy(k[64:], ml[:])
	return k
}

// Ed25519 returns the classical half.
func (privKey PrivKeyEd25519MLDSA65) Ed25519() ed25519.PrivKeyEd25519 {
	return ed25519.PrivKeyEd25519(privKey[:64])
}

// MLDSA65 returns the post-quantum half.
func (privKey PrivKeyEd25519MLDSA65) MLDSA65() mldsa65.PrivKeyMLDSA65 {
	return mldsa65.PrivKeyMLDSA65(privKey[64:])
}

// Bytes marshals the privkey using amino encoding w/ type information.
func (privKey PrivKeyEd25519MLDSA65) Bytes() []byte {
	return amino.MustMarshalAny(privKey)
}

// Sign signs Domain || msg with both halves and returns the ed25519 signature
// followed by the ML-DSA-65 signature.
func (privKey PrivKeyEd25519MLDSA65) Sign(msg []byte) ([]byte, error) {
	m := domainMsg(msg)
	edSig, err := privKey.Ed25519().Sign(m)
	if err != nil {
		return nil, err
	}
	mlSig, err := privKey.MLDSA65().Sign(m)
	if err != nil {
		return nil, err
	}
	sig := make([]byte, 0, SignatureSize)
	return append(append(sig, edSig...), mlSig...), nil
}

// PubKey derives the composite public key.
func (privKey PrivKeyEd25519MLDSA65) PubKey() crypto.PubKey {
	return NewPubKey(
		privKey.Ed25519().PubKey().(ed25519.PubKeyEd25519),
		privKey.MLDSA65().PubKey().(mldsa65.PubKeyMLDSA65),
	)
}

// Equals runs in constant time.
func (privKey PrivKeyEd25519MLDSA65) Equals(other crypto.PrivKey) bool {
	otherKey, ok := other.(PrivKeyEd25519MLDSA65)
	return ok && subtle.ConstantTimeCompare(privKey[:], otherKey[:]) == 1
}

// GenPrivKey generates both halves independently from crypto.CReader().
func GenPrivKey() PrivKeyEd25519MLDSA65 {
	return NewPrivKey(ed25519.GenPrivKey(), mldsa65.GenPrivKey())
}

// GenPrivKeyFromSecret derives both halves from Domain || secret, so the
// ed25519 half differs from ed25519.GenPrivKeyFromSecret(secret).
// NOTE: secret should be the output of a KDF like bcrypt,
// if it's derived from user input.
func GenPrivKeyFromSecret(secret []byte) PrivKeyEd25519MLDSA65 {
	s := domainMsg(secret)
	return NewPrivKey(ed25519.GenPrivKeyFromSecret(s), mldsa65.GenPrivKeyFromSecret(s))
}

// -------------------------------------

var _ crypto.PubKey = PubKeyEd25519MLDSA65{}

// PubKeyEd25519MLDSA65 is the 32-byte ed25519 public key followed by the
// 1952-byte ML-DSA-65 public key. It is one key with one address: a signature
// is valid only if both component signatures verify.
type PubKeyEd25519MLDSA65 [PubKeySize]byte

// NewPubKey assembles a composite public key from its two halves.
func NewPubKey(ed ed25519.PubKeyEd25519, ml mldsa65.PubKeyMLDSA65) PubKeyEd25519MLDSA65 {
	var k PubKeyEd25519MLDSA65
	copy(k[:ed25519.PubKeyEd25519Size], ed[:])
	copy(k[ed25519.PubKeyEd25519Size:], ml[:])
	return k
}

// Ed25519 returns the classical half.
func (pubKey PubKeyEd25519MLDSA65) Ed25519() ed25519.PubKeyEd25519 {
	return ed25519.PubKeyEd25519(pubKey[:ed25519.PubKeyEd25519Size])
}

// MLDSA65 returns the post-quantum half.
func (pubKey PubKeyEd25519MLDSA65) MLDSA65() mldsa65.PubKeyMLDSA65 {
	return mldsa65.PubKeyMLDSA65(pubKey[ed25519.PubKeyEd25519Size:])
}

// Address is the SHA256-20 of the raw composite pubkey bytes.
func (pubKey PubKeyEd25519MLDSA65) Address() crypto.Address {
	return crypto.MustAddressFromBytes(tmhash.SumTruncated(pubKey[:]))
}

// Bytes marshals the PubKey using amino encoding.
func (pubKey PubKeyEd25519MLDSA65) Bytes() []byte {
	return amino.MustMarshalAny(pubKey)
}

// VerifyBytes reports whether sig is exactly SignatureSize bytes and BOTH the
// ed25519 and the ML-DSA-65 halves verify Domain || msg. Both are always
// checked, so the time taken does not tell which half failed.
func (pubKey PubKeyEd25519MLDSA65) VerifyBytes(msg []byte, sig []byte) bool {
	if len(sig) != SignatureSize {
		return false
	}
	m := domainMsg(msg)
	edOK := pubKey.Ed25519().VerifyBytes(m, sig[:ed25519.SignatureSize])
	mlOK := pubKey.MLDSA65().VerifyBytes(m, sig[ed25519.SignatureSize:])
	return edOK && mlOK
}

func (pubKey PubKeyEd25519MLDSA65) String() string {
	return crypto.PubKeyToBech32(pubKey)
}

func (pubKey PubKeyEd25519MLDSA65) Equals(other crypto.PubKey) bool {
	otherKey, ok := other.(PubKeyEd25519MLDSA65)
	return ok && bytes.Equal(pubKey[:], otherKey[:])
}
