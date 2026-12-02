# PR #6537: ML-DSA-65 accounts and the quantum roadmap in docs/LAWS.md

## Context

`docs/LAWS.md` (lines cited at upstream master `67e7dbf08`) holds an advisory
"Quantum Proof Cryptography Roadmap" and a binding rule on new cryptographic
primitives. `docs/CONSTITUTION.md:1442` commits gno.land to quantum-proof
readiness for accounts and validators and defers to the Laws, and
`CONSTITUTION.md:1449` requires the Cryptography Committee's approval for
new primitives. A reviewer should be able to see, clause by clause, what this
PR implements, what it does not claim, and where it conflicts.

## Decision

This PR claims one thing: an opt-in account key type that does not rest on
ECDLP. It does not claim to implement any milestone of the roadmap, and it
needs Cryptography Committee approval before it is enabled on gno.land.

| LAWS.md | Clause | This PR |
|---|---|---|
| 98-104 | Quantum Recovery Commit: two Merkle commits of 64 or more Lamport keys, sha256 and a second hash family | Not implemented. Orthogonal: a recovery commit protects existing curve accounts, this PR offers a new key. See the migration ADR. |
| 105-107 | Deploy the commit, required for validators and new accounts | Not implemented. |
| 108-112, 119-120 | Prevent public key reuse; each tx commits the next address | Not implemented. An ML-DSA-65 account reuses its key like any other account. Lattice signatures are not weakened by reuse the way one-time Lamport keys are, but the rule is about not relying on unproven cryptography, so this does not satisfy it. |
| 113-118 | Study address length and hash function with cryptographers | Not addressed. Addresses stay 20-byte truncated SHA-256. |
| 121-123 | GovDAO may disable key reuse and freeze accounts without a commit | Not addressed. |
| 124-130 | Users may keep secp256k1 addresses; no forced adoption of unproven algorithms | Consistent. The type is opt-in and nothing is deprecated. |
| 131-132 | New quantum-proof key systems must be strictly additive to the usual system until proven by industry for 5 years | **Conflicts as written.** A standalone ML-DSA-65 account replaces the curve key instead of adding to it. FIPS 204 was published in August 2024, so the 5 years end in 2029. The additive form exists today: a 2-of-2 `PubKeyMultisigThreshold` of a curve key and an ML-DSA-65 key, which this PR supports and tests through the ante handler (`TestAnteHandlerHybridMLDSA65Multisig`). |
| 136-148 | Validators: pluggable quantum-proof crypto in Tendermint2 with NT,LLC | Not addressed. `ValidatorParams.PubKeyTypeURLs` accepts ed25519 only. |
| 156-161 | New primitives or implementations need a GovDAO-approved Cryptography Committee | **Not satisfied.** No such committee has reviewed ML-DSA-65 or circl. This is a merge or activation condition, not something code can meet. |
| 163-164 | A need not met by the existing software | Met: no key type today survives an ECDLP break. |
| 166-172 | When an old primitive is deemed insufficient, old and new keys both required for a 7-year testing period with bounties | **Not satisfied by the standalone form.** The 2-of-2 hybrid is the shape this clause asks for, but nothing here requires it, and there is no bounty programme. |

## Alternatives considered

- **Enforce the hybrid in code**: refuse an ML-DSA-65 key unless it signs as a
  constituent of a threshold key that also requires a curve key. That would
  make lines 131 and 166 hold by construction. It needs a rule in the ante
  handler over the multisig tree (each ML-DSA leaf must sit under a threshold
  that cannot be met without a curve leaf), which is new consensus logic
  harder to review than the key itself. It is a reasonable condition to ask
  for; this PR leaves it to review rather than guess.
- **Gate the type behind a param** (`auth` refuses the type until governance
  enables it). Lets the code merge before the Committee rules, with activation
  as the governance act. Small and reviewable; not done here because it adds
  a param with no use until then, but it is the cleanest answer if reviewers
  want the code in before the approval.
- **Do nothing until the Committee exists.** Leaves no post-quantum option for
  any account in the meantime.

## Consequences

- Merging as is makes gno.land's code inconsistent with LAWS.md lines 131,
  156 and 166 until the Committee approves and the standalone form is either
  gated or accepted as an exception. Reviewers should decide which.
- Nothing here advances the user-account roadmap's main mechanism, the
  hash-based recovery commit, nor the validator track. Those are the larger
  work, and the migration ADR sketches them.
