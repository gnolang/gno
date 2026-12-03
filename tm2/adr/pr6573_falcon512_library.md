# PR #XXXX: Falcon-512 implementation, github.com/pornin/go-fn-dsa v0.3.0

## Context

The key type in `prXXXX_falcon512_account_key.md` needs a Falcon
implementation. Hard constraints for the node: it builds with
`CGO_ENABLED=0`, and verification is deterministic and integer-only. Falcon
signing samples a discrete Gaussian with floating-point arithmetic, so it must
not run in consensus. `docs/LAWS.md:156` adds that any new cryptographic
implementation needs the Cryptography Committee's approval.

## Survey (2026-12-03)

| candidate | Falcon | pure Go | notes |
|---|---|---|---|
| Go standard library (go1.25.9) | no | n/a | `crypto/mlkem` only |
| `cloudflare/circl` v1.6.5 and `main` | no | yes | `sign/` has mldsa, slhdsa, ed25519, ed448, bls; no falcon or fndsa |
| `pornin/go-fn-dsa` v0.3.0 | FN-DSA (putative draft) | yes | by Falcon co-author Thomas Pornin, Unlicense, integer-only keygen and verify |
| `algorand/falcon` v0.2.0 | round 3, deterministic | no, cgo | wraps the C reference |
| `open-quantum-safe/liboqs-go` v0.16.0 | round 3 | no, cgo | needs liboqs |

FIPS 206 status: NIST has not published FN-DSA as a final standard. As of
July 2026, the c-fn-dsa README says no draft had been published and the
process "seems to be currently stuck". Not rechecked after that date.

## Decision

Use `github.com/pornin/go-fn-dsa/fndsa` at v0.3.0 (commit `952549e`) as a
direct dependency of the root module, for both verification and signing.

- **Verification is integer-only.** `fndsa.Verify` decodes the key and the
  signature, computes the message representative with SHAKE256, multiplies
  in NTT form modulo q = 12289 and checks the norm bound. The verify path
  (`vrfy.go`, `codec.go`, `mq.go`, `util.go`) contains no floating point.
- **No cgo.** The library's only dependency is `golang.org/x/crypto` for
  SHA-3, which the repository already requires at a newer version; `make tidy`
  added only `github.com/pornin/go-fn-dsa v0.3.0 // indirect` to the contrib
  and misc modules, and changed no other requirement.
- **Signing uses floating point** (Go assembly on amd64, arm64, riscv64 and
  386 with SSE2, integer emulation elsewhere or under the `fndsa_fp_emu`
  build tag). It is reached only from `PrivKeyFalcon512.Sign`, which wallets
  and tests call. The node binary links it, because the type is registered,
  but never executes it: no consensus path signs with an account key.
- **The encoding pinned**, as go-fn-dsa v0.3.0 implements it:
  - verifying key: header `0x09`, then h as 512 coefficients of 14 bits
    (897 bytes), h stored in NTT form, little-endian;
  - signature: header `0x39`, 40-byte nonce, Golomb-Rice compressed s2 padded
    to a fixed 666 bytes, every coefficient within [-840, 840];
  - message representative: mu = SHAKE256(SHAKE256(vk) (64 bytes) || 0x00
    (raw message) || ctx length || ctx || hash OID || message), the same
    construction as ML-DSA's external mu. This PR uses an empty ctx and the
    raw message. tm2's sign bytes already carry the chain id.
- **It is not wire-compatible with Falcon round 3**: the key is in NTT form
  and the public key is hashed into the message. A signature from algorand's
  or liboqs's Falcon does not verify here, and the reverse.

## Alternatives considered

- **Vendor the verify path only** (four files, a few hundred lines) and keep
  go-fn-dsa as a test-only dependency. It removes float code from the node's
  link graph and freezes the encoding in-tree. Not chosen for a comparison
  PR: it adds consensus code this repository would review and maintain alone,
  which is what #6537 avoided with circl. It is the right move if this PR is
  chosen and the Committee prefers in-tree code; `TestGolden` would prove the
  vendored copy agrees.
- **Port the round-3 reference verifier** (`vrfy.c`, `codec.c`, integer-only).
  Interoperates with algorand and liboqs, but it is new consensus code with no
  Go upstream, against an encoding FIPS 206 will replace.
- **cgo libraries**: refused by the `CGO_ENABLED=0` constraint.
- **Wait for circl or the standard library**: neither has Falcon on a known
  date.

## Consequences

- The library's README says the code follows "a prospective guess" at FN-DSA
  and "should right now be used only for tests and concept/prototype
  purposes", and that compatibility will break when the standard lands. That
  is the largest maturity gap against #6537's circl ML-DSA-65, which
  implements a final standard. The activation switch keeps the type inert
  until the Committee and GovDAO accept that.
- A go-fn-dsa upgrade is a consensus change. `TestGolden` is the tripwire: it
  pins the key derivation and a signature that must keep verifying.
- When FIPS 206 is final, the standard encoding should ship as a new key type
  (`fndsa512`), not as a change to this one, so keys already on chain keep
  verifying.
- The Cryptography Committee has not reviewed go-fn-dsa for this use. That
  approval is a condition this PR cannot satisfy by itself.
