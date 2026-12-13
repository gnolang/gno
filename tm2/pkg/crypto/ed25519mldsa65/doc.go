// Package ed25519mldsa65 implements a composite tm2 key type: an ed25519 key
// and an ML-DSA-65 key (FIPS 204) bound into one public key with one address.
// A signature is the ed25519 signature followed by the ML-DSA-65 signature,
// both over Domain || msg, and it is valid only if both verify.
//
// It is a composite key, not a 2-of-2 multisig: one key type, one fixed
// encoding, no threshold logic in consensus. It is meant for validator
// consensus keys only, so a forged signature needs a break of both schemes.
// Sizes: public key 1984 bytes, signature 3373 bytes, private key 96 bytes.
// See tm2/adr/pr6574_mldsa65_validators_first.md.
package ed25519mldsa65
