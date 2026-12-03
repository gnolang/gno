// Package mldsa65 implements a tm2 key type backed by ML-DSA-65, the
// module-lattice signature scheme of FIPS 204 (security category 3), on
// github.com/cloudflare/circl.
//
// Public keys are 1952 bytes and signatures 3309 bytes. The private key is the
// 32-byte FIPS 204 seed, expanded on use. Addresses are the SHA256-20 of the
// raw public key, as for the other key types. Signing is deterministic with an
// empty context string.
//
// The package is the one #6537 adds for account keys. This branch uses it for
// validator consensus keys instead: the p2p handshake and the remote signer
// stay out of scope. See tm2/adr/pr6574_mldsa65_validators_first.md.
package mldsa65
