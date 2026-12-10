# PR #6537: ML-DSA-65 implementation, cloudflare/circl v1.6.1

## Context

The key type in `pr6537_mldsa65_account_key.md` needs an ML-DSA-65
implementation. Its verifier runs inside consensus, so it must be deterministic, give
the same bytes on every platform, and be maintained by people who track
FIPS 204 errata. `docs/LAWS.md:156` adds that any new cryptographic
implementation needs the Cryptography Committee's approval, see
`pr6537_mldsa65_laws_relation.md`.

## Decision

Use `github.com/cloudflare/circl/sign/mldsa/mldsa65` at v1.6.1, as a direct
dependency of the root module.

- **Standard library: not available.** The module builds with go1.25.9,
  whose standard library has `crypto/mlkem` (key encapsulation) and no ML-DSA
  package. If a later Go release exports ML-DSA, switching is a dependency
  change only: FIPS 204 fixes the key and signature encodings, and
  `TestGolden` would prove the two agree on derived keys and on the pinned
  signature before the switch.
- **Version.** v1.6.1 is the newest circl release that raises no
  `golang.org/x/*` module the repository already pins; the previous round
  found that v1.6.5 would raise five of them. Bumping `golang.org/x/*` across
  the repository's Go modules is a separate change with its own review.
  `make tidy` added circl as an indirect requirement to the `go.mod` or
  `go.sum` of the contrib and misc modules and changed nothing else there.
- **What circl brings.** Go, no cgo. It is maintained by Cloudflare's
  research team, followed the drafts since Dilithium and implements the final
  FIPS 204, including the context string and the 32-byte seed key generation
  this package relies on. It is already deployed in production TLS stacks
  for its post-quantum schemes.

## Alternatives considered

- **Wait for the standard library.** No ML-DSA in go1.25, and no committed
  release for a public one. Waiting blocks the feature on an unknown date.
- **Vendor or write an implementation.** More code in the consensus path that
  this repository would have to review and maintain alone, against the
  Committee rule's intent.
- **liboqs through cgo** (Open Quantum Safe). Broad, well tested, but cgo in
  the node binary breaks static and cross builds and is not used anywhere in
  tm2 today.
- **Younger standalone Go ports.** Less deployed and fewer maintainers than
  circl.

## Consequences

- One new module in `go.sum` of every module that links tm2 crypto, at a
  version pinned by `go.mod`. A circl upgrade is a consensus-relevant change
  and should be reviewed as one; `TestGolden` is the tripwire.
- The Cryptography Committee has not reviewed circl for this use. That
  approval is a merge condition this PR cannot satisfy by itself.
