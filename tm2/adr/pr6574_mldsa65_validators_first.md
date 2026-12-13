# PR #6574: composite ed25519 + ML-DSA-65 validator keys

## Context

Post-quantum work on gno.land was split between account keys (#6537
ML-DSA-65, #6573 Falcon-512) and validator keys (this PR). Jae Kwon's post of
2026-12-05 ("quantum-ai-keys", gno.land blog) settled the order:

- Accounts need no new key type. Account keys derive from a BIP-39 seed, and a
  curve break yields a private key, not the seed. The account answer is a
  recovery fork in which owners re-key by proving seed knowledge. #6537 and
  #6573 are parked as reference, not proposed for merge.
- Validators are the exception. Consensus keys are random ed25519, not seed
  derived, so there is no seed to recover from. They sign every block, so they
  cannot be frozen without halting the chain, and bridges and light clients
  trust them. The proposal is a hybrid key requiring both signatures, ed25519
  plus ML-DSA, "composite or 2-of-2", per the 7-year rule of `docs/LAWS.md`.

`docs/LAWS.md` (upstream master `67e7dbf08`): the Validators roadmap
(`LAWS.md:134-152`) asks for pluggable quantum-proof cryptography in
Tendermint2 with NT,LLC, and notes validator keys "must remain secure even
after public key exposure" (`LAWS.md:138`). Any new primitive needs the
Cryptography Committee (`LAWS.md:156`), and a replacement must keep the old and
new keys "both required" for 7 years (`LAWS.md:166-171`).

**Approval status: none.** No Cryptography Committee has reviewed ML-DSA-65,
circl v1.6.1, the composite construction or this integration, and NT,LLC has
not approved this change to Tendermint2. This PR claims neither.

## Decision

1. **A composite key type, `tm2/pkg/crypto/ed25519mldsa65`.**
   `PubKeyEd25519MLDSA65` is the 32-byte ed25519 key followed by the
   1952-byte ML-DSA-65 key (1984 bytes), with one address, the SHA256-20 of
   those bytes. A signature is the 64-byte ed25519 signature followed by the
   3309-byte ML-DSA-65 signature (3373 bytes). `VerifyBytes` requires the
   exact length and checks both halves, always both, and returns true only if
   both verify. The private key is the 64-byte ed25519 key followed by the
   32-byte ML-DSA-65 seed. Amino registration, genproto2 and codec parity
   follow the existing key packages. The ML-DSA-65 half reuses
   `tm2/pkg/crypto/mldsa65` (copied from #6537 at `3fca366d7`, same bytes,
   golden vectors and circl version).
2. **Domain separation.** Each half signs
   `"gno.land/tm2/crypto/ed25519mldsa65/v1\x00" || msg`, not `msg`. A composite
   signature therefore cannot be stripped into a valid standalone ed25519 or
   ML-DSA-65 signature of the same message, even if an operator reuses a
   component key elsewhere. Tested.
3. **The composite is the only PQ validator key.** It joins
   `validatorPubKeyTypeURLs`, the types a chain *may* allow. Standalone
   ML-DSA-65 is removed from that set: a chain listing it in
   `ValidatorParams.PubKeyTypeURLs` fails `ValidateConsensusParams`, and
   `gnoland secrets init --key-type mldsa65` is refused. Removal broke
   nothing: the standalone type was off by default and never on a live
   chain. `DefaultValidatorParams` stays ed25519 only, so the composite is off
   until a genesis lists it. The list is the existing gate, enforced by
   `InitChainer`, gno.land's `EndBlocker` and tm2's `validateValidatorUpdates`.
   The `mldsa65` package stays, as the composite's component.
4. **Key generation.** `gnoland secrets init --key-type ed25519-mldsa65`
   writes a composite `priv_validator_key.json` that the local signer loads
   and signs with. Default `ed25519`.
5. **Re-keying uses the existing path.** An ed25519 validator moves to a
   composite key through `valopers.UpdateSigningKey`, which ends in a
   `valset:proposed` removing the ed25519 entry and adding the composite at
   the same power. #6579 (`r/gnops/valkeys`) adds an announce step before it
   and calls the same function at `Activate`; it accepts the composite as is
   (see Rotation). The address changes, since it is derived from the key.
6. **Consensus bounds.** `MaxSignatureSize` becomes 3373 (it was 64), and
   the vote channel receive capacity grows from 1024 to 4397 bytes. A vote with
   a composite signature is 3552 bytes (`MaxVoteBytesEd25519MLDSA65`). This is a
   loosened safeguard for every chain; see Consequences.

Tests: composite sign and verify; a signature with only one valid half, a
zeroed half, a flipped byte in either half, a half from another key, a bare
half, or a wrong length is refused; halves are domain separated; amino binary,
JSON and bech32 round trips; codec parity. In consensus: a vote signed by only
one half is refused by `Vote.Verify`, by both accepted; a mixed set of two
ed25519 and two composite validators reaches a verified commit that survives an
amino round trip and fails with a flipped byte in either half; size bounds;
params validation refusing standalone ML-DSA-65; the EndBlocker re-key accepted
with the composite listed and whole-rejected without, and a standalone
ML-DSA-65 key refused; a composite genesis validator. The ante handler refuses
the composite as an account key before charging gas.

## Why composite and not a 2-of-2 multisig

tm2 already has `PubKeyMultisigThreshold`, and a 2-of-2 of an ed25519 and an
ML-DSA-65 key would also require both signatures. The composite is preferred:

- One key type with a fixed encoding: the pubkey and signature sizes are
  constants, so `MaxSignatureSize`, the vote size and the channel capacity are
  exact. A multisig signature is an amino `Multisignature` with a bit array,
  variable in encoding, and its pubkey can nest.
- No threshold logic in consensus. Verification is two calls and an AND. The
  multisig path brings bit arrays, recursion bounds and the decode of
  untrusted signature bytes into the vote path.
- One type URL to allow-list. A multisig allow-list entry would allow every
  threshold and every constituent type unless consensus learned to inspect
  its structure.
- It is the shape of the IETF composite ML-DSA work (draft-ietf-lamps-pq-composite-sigs),
  which this does not claim to implement byte for byte.

## Why ed25519 as the classical half

Jae's post names ed25519. Every gno.land validator key is ed25519 today, so an
operator keeps the same classical primitive, the same tmkms and HSM support
for that half, and the same verification cost. Using it keeps the change to one
new primitive, ML-DSA-65, as `LAWS.md:166-171` asks.

**Open: secp256k1 as the classical half.** clockworkgr proposed on #6572
(2026-12-04) a composite with secp256k1, after #6375, and tbruyelle gave it a
+1 as a first step. Not implemented here. The question for review is whether
any constraint (hardware support, a shared curve with account keys) outweighs
following the post and the existing validator curve. The construction above
works for either; a second type URL would be needed.

## Rotation through #6579

`r/gnops/valkeys` (#6579, head `2a874fdf0`) needs no change to accept the
composite:

- `decodePubKey` reads the Any wrapper and one bytes field of any length, so
  the composite decodes and its type URL, `/tm.PubKeyEd25519MLDSA65`, is
  checked against `sysparams.GetValsetPubKeyTypes()`.
- `chain.PubKeyAddress` decodes it once the node binary registers the type,
  which this PR does through `tm2/pkg/bft/types`.
- A 3373-byte proof fits `MaxProofBytes` (8192). It is stored and flagged
  unverified, as for any non-ed25519 type.
- `Activate` passes the key to `valopers.UpdateSigningKey`, whose allow-list
  check and `valset:proposed` path are what this PR tests.

A possible follow-up on #6579, not pushed: verify the ed25519 half of a
composite proof on chain (the first 32 key bytes, the first 64 signature
bytes, over the composite domain prefix plus `ProofMessage`). That proves
possession of half the key without an ML-DSA-65 verifier in gno. Full
verification needs a `crypto/mldsa65` native.

## Out of scope, written down

- **Remote signer (tmkms, gnokms).** `privval` and the upstream signer
  config pin ed25519. Measured with tmkms 0.15.0
  (https://github.com/gnolang/gno/pull/6574#issuecomment-7390154015): with
  ed25519 the remote path is not slower. A PQ key breaks on key type, not
  size: tmkms has no ML-DSA key, the privval `PublicKey` oneof has only
  ed25519 and secp256k1, and tmkms checks that a signature is 64 bytes. A
  composite signed-vote response is about 3.5 KB, under the 10 KB limit in
  `privval/upstream/protoio.go`. gnokms (amino, 1 MiB limit) is the shorter
  path. A hardware KMS may hold the ed25519 half but not the ML-DSA-65 half.
- **p2p SecretConnection.** The handshake is X25519 plus an ed25519 node key.
  A composite consensus key leaves node identity and transport classical.
- **Light clients and bridges.** They verify the commit: about 3.4 KB more per
  composite validator per header, and both verifications.
- **Evidence.** `DuplicateVoteEvidence` carries two votes and the pubkey,
  about 9 KB for a composite validator. `MaxEvidenceBytes` (484) is
  referenced nowhere outside its definition today, so nothing breaks, but it
  is no longer true.

## Alternatives considered

- **Standalone ML-DSA-65 validator keys** (this PR's first version). Replaces
  ed25519 with an unproven primitive, which `LAWS.md:166-171` does not allow
  and which Jae's "requiring both" rules out. Removed.
- **2-of-2 `PubKeyMultisigThreshold`.** See above.
- **Keep `MaxSignatureSize` at 64 and check size per key type.**
  `ValidateBasic` has no access to the validator set, so the bound would move
  into `VoteSet.AddVote`, after decoding. Cleaner for chains that never
  enable the composite; left open for review.
- **Raise `MaxBlockOverheadBytes` now.** It changes which consensus params
  validate, for every chain. Left to measurement and review.

## Consequences

- **Every chain** now accepts a 3373-byte signature in a vote or proposal
  before verification, and buffers 4397 bytes per vote message instead of
  1024. A peer can make a node decode larger votes; the signature still fails
  verification against an ed25519 validator. The connection-wide receive
  budget (`defaultMaxRecvBufferBytes`, 20 MB) is unchanged.
- **Block overhead.** `MaxBlockOverheadBytes` (128 KB) is sized for "roughly
  780 validators" at about 167 bytes each. A composite commit signature costs
  about 3.5 KB (527 KB of commit at 150 validators, BENCHMARKS.md), so an
  all-composite set passes the allowance at about 37 validators. Past that, a `MaxTxBytes`-sized tx no longer fits beside the
  commit. A chain must not list the composite for more validators than that
  until the allowance scales with the set. First blocker before real use.
- **Gossip.** Measured for standalone ML-DSA-65
  (https://github.com/gnolang/gno/pull/6574#issuecomment-7383139863): vote
  bytes per node about 15x, CPU about 3.8x, block time +8% at 30 validators;
  a bounded peer count (about 10) cuts vote traffic about 3x
  (https://github.com/gnolang/gno/pull/6574#issuecomment-7390154015). The
  composite adds 64 bytes and one ed25519 verification per vote on top, under
  2% of the size.
- **Re-keying needs a sign-state reset.** A node whose key changed refuses to
  start until its privval sign state is reset, seen on the devnet for
  standalone ML-DSA-65. The operator runbook must reset it with the key.
