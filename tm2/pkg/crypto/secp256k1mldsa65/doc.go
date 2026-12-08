// Package secp256k1mldsa65 implements a composite tm2 key type: a secp256k1
// key and an ML-DSA-65 key (FIPS 204) bound into one public key with one
// address. A signature is the secp256k1 signature followed by the ML-DSA-65
// signature, both over Domain || msg, and it is valid only if both verify.
//
// It is a composite key, not a 2-of-2 multisig: one key type, one fixed
// encoding, no threshold logic in consensus. It is meant for validator
// consensus keys only, so a forged signature needs a break of both schemes.
// Sizes: public key 1985 bytes, signature 3373 bytes, private key 64 bytes.
//
// The secp256k1 half is a plain ECDSA signature (R || S, low S) over
// SHA-256(Domain || msg), so a verifier that has no ML-DSA-65, such as an
// Ethereum light client using ecrecover, can still check that half alone.
// See tm2/adr/prxxxx_secp256k1_mldsa65_validators.md.
package secp256k1mldsa65
