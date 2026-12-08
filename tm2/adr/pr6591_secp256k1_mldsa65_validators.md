# PR #6591: composite secp256k1 + ML-DSA-65 validator keys

## Context

#6574 proposes a composite validator consensus key, ed25519 + ML-DSA-65, where
a signature is valid only if both halves verify. Its ADR leaves one question
open: secp256k1 as the classical half, proposed on #6572 (2026-12-04). This PR
is that alternative, built the same way so the two can be compared line by
line. It is a proposal, not meant to merge beside #6574: one of the two
classical halves should be picked.

Why validators and why a hybrid key at all is argued in #6574's ADR
(`tm2/adr/pr6574_mldsa65_validators_first.md`) and is not repeated here:
consensus keys are not seed derived, they sign every block, and
`docs/LAWS.md:166-171` asks for the old and the new key to be both required.

Why secp256k1 as the classical half:

- **An Ethereum light client can verify it.** A secp256k1 signature costs
  about 3k gas through `ecrecover`; ed25519 in Solidity costs about 221k
  (#6375). No ML-DSA precompile is scheduled, and ML-DSA verified in Solidity
  is above 1M gas per signature (sources on #6572). With this composite, a
  bridge contract checks the secp256k1 half today, at today's cost and
  today's security, and adds the ML-DSA-65 half when a precompile exists. With
  an ed25519 composite it can afford neither half.
- **It is not a new primitive for the chain.** secp256k1 is the default
  account key: every node already verifies it for every transaction, with the
  same code. The change still adds exactly one new primitive, ML-DSA-65.
- **Remote signers already speak it.** The upstream privval `PublicKey` oneof
  carries ed25519 and secp256k1 (`tm2/pkg/bft/privval/upstream/translator_pb.go`),
  and tmkms holds secp256k1 consensus keys. Neither can sign the composite
  yet; see Out of scope.

**Approval status: none.** No Cryptography Committee has reviewed ML-DSA-65,
circl v1.6.1, the composite construction or this integration, and NT,LLC has
not approved this change to Tendermint2. This PR claims neither.

## Decision

Each point mirrors #6574; what differs is marked.

1. **A composite key type, `tm2/pkg/crypto/secp256k1mldsa65`.**
   `PubKeySecp256k1MLDSA65` is the 33-byte compressed secp256k1 key followed
   by the 1952-byte ML-DSA-65 key (1985 bytes; #6574: 1984), with one address,
   the SHA256-20 of those bytes. A signature is the 64-byte secp256k1
   signature (R || S, low S) followed by the 3309-byte ML-DSA-65 signature:
   3373 bytes, the same as #6574, so every size bound below is the same
   number. `VerifyBytes` requires the exact length and checks both halves,
   always both, and returns true only if both verify. The private key is the
   32-byte secp256k1 key followed by the 32-byte ML-DSA-65 seed (64 bytes;
   #6574: 96). Amino registration, genproto2 and codec parity follow the
   existing key packages. The ML-DSA-65 half is `tm2/pkg/crypto/mldsa65`, the
   same bytes as in #6574 (copied there from #6537).
2. **Domain separation.** Each half signs
   `"gno.land/tm2/crypto/secp256k1mldsa65/v1\x00" || msg`. A composite
   signature therefore cannot be stripped into a standalone secp256k1 or
   ML-DSA-65 signature of the same message, and the domain differs from
   #6574's, so the two composites cannot be confused either.
3. **The secp256k1 half stays a standard signature** (differs from #6574 only
   in what it enables). It is ECDSA over `SHA-256(domain || msg)`, produced
   and checked by the existing `secp256k1` package. A verifier with no
   ML-DSA-65 computes that hash and checks the first 64 bytes; a test does so
   with btcec directly. High-S signatures are refused, as for a standalone
   secp256k1 key, so nobody but the signer can restate a vote under other
   bytes.
4. **The composite is the only PQ validator key.** It joins
   `validatorPubKeyTypeURLs`, the types a chain *may* allow.
   `DefaultValidatorParams` stays ed25519 only, so the composite is off until
   a genesis lists `/tm.PubKeySecp256k1MLDSA65` in
   `ValidatorParams.PubKeyTypeURLs`, the existing gate enforced by
   `InitChainer`, gno.land's `EndBlocker` and tm2's
   `validateValidatorUpdates`. Standalone ML-DSA-65 and standalone secp256k1
   are both refused as validator keys. Standalone secp256k1 is #6375's
   subject and is not needed for this PR.
5. **Key generation.** `gnoland secrets init --key-type secp256k1-mldsa65`
   writes a composite `priv_validator_key.json` that the local signer loads
   and signs with. Default `ed25519`.
6. **Re-keying uses the existing path.** An ed25519 validator moves to the
   composite through `valopers.UpdateSigningKey`, which ends in a
   `valset:proposed` removing the old entry and adding the composite at the
   same power. The address changes, since it is derived from the key.
7. **Consensus bounds.** `MaxSignatureSize` becomes 3373 (it was 64) and the
   vote channel receive capacity grows from 1024 to 4397 bytes. A vote with a
   composite signature is at most 3552 bytes
   (`MaxVoteBytesSecp256k1MLDSA65`). Same numbers as #6574, and the same
   loosened safeguard for every chain; see Consequences.

Tests, as in #6574 with the classical half swapped: composite sign and
verify; a signature with only one valid half, a zeroed half, a flipped byte in
either half, a half from another key, a bare half or a wrong length is
refused; halves are domain separated; amino binary, JSON and bech32 round
trips; codec parity. In consensus: a vote signed by only one half is refused
by `Vote.Verify`, by both accepted; a mixed set of two ed25519 and two
composite validators reaches a verified commit that survives an amino round
trip and fails with a flipped byte in either half; size bounds; params
validation; the EndBlocker re-key accepted with the composite listed and
whole-rejected without; a composite genesis validator; the ante handler
refuses the composite as an account key. Added here: the secp256k1 half
verified with btcec alone and its high-S twin refused, and a golden test
pinning derivation, key layout, address and signature.

## Compared with the ed25519 composite (#6574)

Same machine (Apple M4 Pro), numbers in the benchmarks file.

| | ed25519 + ML-DSA-65 | secp256k1 + ML-DSA-65 |
|---|---:|---:|
| public key | 1984 B | 1985 B |
| signature | 3373 B | 3373 B |
| private key | 96 B | 64 B |
| verify, one signature | 117 µs | 173 µs |
| `VerifyCommit`, 150 composite validators | 17.9 ms | 26.4 ms |
| commit, 150 composite validators | 527 KB | 527 KB |
| classical half on the EVM | about 221k gas | about 3k gas (`ecrecover`) |
| classical half is what validators run today | yes | no |

Sizes, and therefore every gossip and block-size result measured on #6574,
carry over. Verification is about 1.5x slower, the cost of ECDSA against
ed25519. What is bought is the EVM column.

## Open questions

- **Does the 7-year rule require the *old* validator key?** `LAWS.md:166-171`
  says the old and new pubkeys are both required. Validators run ed25519
  today, so read strictly, #6574's composite is the one that keeps the old
  key. This PR keeps a classical key that the chain already uses and that
  LAWS.md names in its own example, but not the validators' current one. A
  ruling is needed before choosing.
- **Address from the secp256k1 half.** #6572 proposed deriving the address
  from the secp256k1 half, so that a validator keeps its address when a chain
  moves from secp256k1 (#6375) to the composite. Not done: master has no
  secp256k1 validators, so there is no address to keep yet, and an address
  that does not commit to the ML-DSA-65 key lets two different composite keys
  share one. It also needs an in-place key change at an unchanged address in
  the validator-set update path, which is not checked here. To decide with
  #6375.
- **ML-DSA level.** ML-DSA-65 mirrors #6574. If the point of secp256k1 is the
  EVM, the level should be the one an EVM precompile verifies (EIP-8051 and
  EIP-8355 are drafts and differ). Changing the level means another type URL.
- **Recovery id.** The secp256k1 half is 64 bytes, without the recovery
  byte `ecrecover` takes. A relayer can supply it, or a contract can try both
  values. Adding it to the signature would make it 3374 bytes.
- Per-key-type signature bounds, and the exact composite encoding, as in
  #6574.

## Out of scope, written down

As in #6574, unless noted.

- **Remote signer (tmkms, gnokms).** tmkms has no ML-DSA key and checks that
  a signature is 64 bytes, so it cannot sign either composite. gnokms (amino,
  1 MiB limit) is the shorter path. A hardware KMS that holds secp256k1 keys
  can hold the classical half.
- **Light clients and bridges.** No light client is changed here. One that
  checks only the secp256k1 half gets classical security from a composite
  set, not post-quantum security.
- **Validator-set hash.** `Validator.Bytes()` commits to the full public key,
  so a validator-set update carries about 2 KB per composite validator.
  #6572 proposes committing to the ML-DSA-65 key by digest; not done.
- **p2p SecretConnection, evidence size, `MaxBlockOverheadBytes`.** Unchanged
  and as described in #6574.

## Alternatives considered

- **ed25519 + ML-DSA-65**, #6574. See the comparison above.
- **Both composites allowed.** Two type URLs, two domains, twice the review
  for a committee. Nothing prevents it technically; not proposed.
- **secp256k1 standalone first, composite later** (#6375 then this). That is
  the order #6572 proposes. This PR does not depend on #6375: an ed25519
  validator can re-key straight to the composite.
- **2-of-2 `PubKeyMultisigThreshold`, standalone ML-DSA-65.** Rejected for
  the reasons in #6574's ADR.

## Consequences

- **Every chain** now accepts a 3373-byte signature in a vote or proposal
  before verification, and buffers 4397 bytes per vote message instead of
  1024. A peer can make a node decode larger votes; the signature still fails
  verification against an ed25519 validator. Same as #6574.
- **Block overhead.** A composite commit signature costs about 3.5 KB, so an
  all-composite set passes `MaxBlockOverheadBytes` (128 KB) at about 37
  validators. First blocker before real use, same as #6574.
- **CPU.** `VerifyCommit` for 150 composite validators takes 26.4 ms here,
  against 4.4 ms for ed25519 and 17.9 ms for the ed25519 composite. About a
  third of one verification is unpacking the ML-DSA-65 public key again on
  every call; caching the unpacked key per validator would remove it, for
  either composite. Not done, to keep `mldsa65` as #6537 has it.
- **Two secp256k1 implementations decide consensus.** The `libsecp256k1`
  build tag swaps btcec for the C library. Both refuse high-S signatures, and
  both already decide transaction validity, so this is not new, but with this
  PR they also decide whether a vote counts.
- **Re-keying needs a sign-state reset**, as #6574 found on a devnet.
