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

That last condition is enforced by the code, not left to process. The key
type ships behind an activation switch, the auth param `mldsa65_enabled`
(`auth:p:mldsa65_enabled`), which is false by default and false for any
params stored or exported before the field existed. While it is false:

- the ante handler refuses, before charging any verification gas, a
  transaction where a signer's key is an ML-DSA-65 key or a multisig holding
  one at any depth, signed or not (`DefaultSigVerificationGasConsumer`). That
  covers the key carried in the signature for a first-time signer, a key
  already stored on the account, a session key, and every multisig
  constituent, because each of them reaches that function before
  `VerifyBytes`;
- `MsgCreateSession` refuses an ML-DSA-65 session key, alone or inside a
  multisig, so the disabled type does not enter state through a session.

A chain turns it on at genesis through its auth params, or later through a
GovDAO proposal built with `r/sys/params.NewSysParamBoolPropRequest("auth",
"p", "mldsa65_enabled", true)`; the auth keeper rejects any value that is not
a bool. On gno.land the intended sequence is: the Committee rules on
ML-DSA-65 and circl, then GovDAO passes that proposal. Turning it back off
makes ML-DSA-65 accounts unable to sign again; their funds stay where they
are until it is re-enabled.

Limits of the gate, stated so nobody reads more into it:

- It lives in `DefaultSigVerificationGasConsumer`, which gno.land wires
  (`gno.land/pkg/gnoland/app.go`). A tm2 app passing its own consumer must
  apply `auth.ContainsMLDSA65` itself.
- A genesis whose signatures are not verified (`VerifyGenesisSignatures`
  false, including hardfork replay) is trusted as a whole, as today: its txs
  execute without any signature check, so the gate has nothing to refuse.
  Replay does not store a disabled ML-DSA-65 key on an account.
- `gnogenesis verify` does not yet apply the gate when it checks genesis tx
  signatures offline.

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
| 156-161 | New primitives or implementations need a GovDAO-approved Cryptography Committee | **Enforced as an activation gate.** No such committee has reviewed ML-DSA-65 or circl yet, so the type ships disabled (`mldsa65_enabled = false`) and no ML-DSA-65 signature is verified on a chain until its governance enables it. On gno.land that proposal is meant to follow the Committee's approval. The code holds the key type off; it cannot judge the review itself, so the order of the two acts is GovDAO's to keep. |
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
- **An allow-list of key types** in auth params, in the style of
  `ValidatorParams.PubKeyTypeURLs`. More general, but it would have to list
  ed25519 and secp256k1 too, and a governance mistake there could lock every
  account out. A single bool for the one new type cannot touch existing keys.
  Chosen: the bool, appended last in `auth.Params`.
- **Do nothing until the Committee exists.** Leaves no post-quantum option for
  any account in the meantime.

## Consequences

- Line 156 holds at merge: the code is present but inert on any chain whose
  governance has not enabled it, which is every chain by default.
- Lines 131 and 166 remain a reviewer decision. Once enabled, the standalone
  form is accepted as well as the hybrid; enforcing the hybrid (above) or
  accepting the standalone form as an exception is for reviewers and the
  Committee to choose. The switch does not decide it.
- `TestAppHashCrossrealm38` is repinned: the new field is one more key under
  `auth:p`.
- Nothing here advances the user-account roadmap's main mechanism, the
  hash-based recovery commit, nor the validator track. Those are the larger
  work, and the migration ADR sketches them.
