// Package mldsa65 implements a tm2 account key type backed by ML-DSA-65, the
// module-lattice signature scheme of FIPS 204 (security category 3), on
// github.com/cloudflare/circl.
//
// Public keys are 1952 bytes and signatures 3309 bytes. The private key is the
// 32-byte FIPS 204 seed, expanded on use. Addresses are the SHA256-20 of the
// raw public key, as for the other key types. Signing is hedged (randomized,
// the FIPS 204 default) with an empty context string, so signatures are not
// deterministic.
//
// It is an account key only: validators, the p2p handshake and key rotation
// are out of scope. See tm2/adr/pr6537_*.md.
package mldsa65
