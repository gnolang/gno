// Package falcon512 implements a tm2 account key type backed by Falcon-512,
// the NTRU-lattice signature scheme NIST is standardising as FN-DSA (FIPS 206,
// not final), on github.com/pornin/go-fn-dsa.
//
// Public keys are 897 bytes and signatures 666 bytes. The private key is a
// 32-byte seed, expanded on use. Addresses are the SHA256-20 of the raw public
// key, as for the other key types. Signatures are hedged (randomised), over the
// raw message, with an empty context string. Verification is integer-only.
//
// The byte encoding is the one go-fn-dsa v0.3.0 implements, its guess at the
// FN-DSA draft, and is pinned by TestGolden. It is not wire-compatible with
// Falcon round 3. A final FIPS 206 that differs would ship as a new key type.
//
// It is an account key only: validators, the p2p handshake and key rotation
// are out of scope. See tm2/adr/pr6573_falcon512_*.md.
package falcon512
