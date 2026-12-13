package types

import (
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1mldsa65"
)

// MaxSignatureSize is a maximum allowed signature size for the Proposal
// and Vote. It covers every key type validatorPubKeyTypeURLs knows, so a
// composite secp256k1 + ML-DSA-65 validator's 3373-byte signature passes
// ValidateBasic; whether the signature is valid is still checked against the
// validator's key.
const MaxSignatureSize = max(ed25519.SignatureSize, secp256k1.SignatureSize, secp256k1mldsa65.SignatureSize)

// Signable is an interface for all signable things.
// It typically removes signatures before serializing.
// SignBytes returns the bytes to be signed
// NOTE: chainIDs are part of the SignBytes but not
// necessarily the object themselves.
// NOTE: Expected to panic if there is an error marshalling.
type Signable interface {
	SignBytes(chainID string) []byte
}
