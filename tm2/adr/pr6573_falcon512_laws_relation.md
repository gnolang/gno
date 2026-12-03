# PR #XXXX: Falcon-512 accounts, docs/LAWS.md, activation and upgrade

## Context

`docs/LAWS.md` (lines cited at upstream master `67e7dbf08`) holds an advisory
"Quantum Proof Cryptography Roadmap" and a binding rule on new cryptographic
primitives. `docs/CONSTITUTION.md:1442` commits gno.land to quantum-proof
readiness and `CONSTITUTION.md:1449` requires the Cryptography Committee's
approval for new primitives. The #6537 review (omarsy) raised four points that
apply to this PR word for word: upgrade coordination, hybrid-only activation,
the disable and recovery story, and separate derivation domains. This ADR
answers them for Falcon-512.

## Decision

This PR claims one thing: an opt-in account key type that does not rest on
ECDLP. It implements no milestone of the roadmap, and it needs Cryptography
Committee approval before it is enabled on gno.land.

That condition is enforced by code. The type ships behind
`auth:p:falcon512_enabled`, false by default and false for any params stored
or exported before the field existed. While false, the ante handler refuses a
signer key that is, or holds at any depth, a Falcon-512 key, before charging
verification gas, and `MsgCreateSession` refuses one as a session key. A
chain turns it on at genesis or by a GovDAO proposal built with
`r/sys/params.NewSysParamBoolPropRequest("auth", "p", "falcon512_enabled",
true)`; the auth keeper rejects any value that is not a bool.

Limits of the gate, same as #6537: it lives in
`DefaultSigVerificationGasConsumer`, which gno.land wires, so a tm2 app with
its own consumer must call `auth.ContainsFalcon512` itself; a genesis whose
signatures are not verified is trusted as a whole; `gnogenesis verify` does not
apply the gate offline.

| LAWS.md | Clause | This PR |
|---|---|---|
| 98-104 | Quantum Recovery Commit (Lamport keys under two hash families) | Not implemented. Orthogonal: it protects existing curve accounts, this PR offers a new key. |
| 105-107 | Require the commit for validators and new accounts | Not implemented. |
| 108-112, 119-120 | Prevent public key reuse | Not implemented. A Falcon-512 account reuses its key like any other. Falcon is a many-time scheme, but the rule is about not relying on unproven cryptography, so this does not satisfy it. |
| 113-118 | Address length and hash function | Not addressed. Addresses stay 20-byte truncated SHA-256. |
| 121-123 | GovDAO may disable key reuse and freeze accounts | Not addressed. |
| 124-130 | No forced adoption of unproven algorithms | Consistent. Opt-in, nothing deprecated. |
| 131-132 | New PQ key systems strictly additive until proven by industry for 5 years | **Conflicts as written for the standalone form, more than #6537.** FIPS 206 is not even published, so the 5-year clock has not started; ML-DSA's started with FIPS 204 in August 2024. The additive form, a 2-of-2 of a curve key and a Falcon-512 key, is supported and tested (`TestAnteHandlerHybridFalcon512Multisig`). |
| 136-148 | Validators: pluggable PQ crypto in Tendermint2 with NT,LLC | Not addressed. `ValidatorParams.PubKeyTypeURLs` stays ed25519. |
| 156-161 | Cryptography Committee approval | **Enforced as an activation gate.** No committee has reviewed Falcon-512 or go-fn-dsa. The code holds the type off; the order of approval then proposal is GovDAO's to keep. |
| 163-164 | A need not met by existing software | Met: no key type survives an ECDLP break. |
| 166-172 | Old and new keys both required for 7 years, with bounties | **Not satisfied by the standalone form.** The 2-of-2 hybrid is that shape; nothing here requires it. |

### Review point 1: upgrade coordination

Registering the amino type changes what a node does with a transaction that
carries a Falcon-512 key, even with the switch off: an old binary fails to
decode it, a new binary decodes it and refuses it in the ante handler with
`InvalidPubKey`. The two produce different results, so different
`LastResultsHash` values, and nodes on mixed versions would fork on the first
such transaction. This PR therefore ships only as a **coordinated upgrade at a
fixed height**, never as a rolling one. Before it ships, the upgrade should be
rehearsed on a testnet (Onyx or equivalent): restart from a snapshot taken
before the upgrade height, and a fresh node syncing across it, both with a
Falcon-512 transaction submitted near the boundary.

### Review point 2: hybrid-only for the first activation

Recommendation for gno.land: the first activation should be hybrid-only, as
lines 131 and 166 ask. This PR does not enforce it, for the same reason as
#6537: enforcement needs a new rule over the multisig tree (every Falcon leaf
must sit under a threshold that cannot be met without a curve leaf, and the
same for session keys), which is new consensus logic. If reviewers choose
hybrid-only, it should land in whichever of the two PRs is kept, as a second
param (`falcon512_standalone_enabled`, false by default) checked in the same
two places as the switch, with tests for single signer, nested multisig and
session keys. The Committee's approval, when it exists, should be recorded in
the GovDAO proposal that flips the switch, by reference to its decision.

### Review point 3: disabling, pausing and recovery

Turning `falcon512_enabled` back off freezes every account whose key holds a
Falcon-512 leaf, hybrid accounts included: their funds stay in place and
cannot move until it is re-enabled. That is the intended emergency brake if
Falcon-512 or go-fn-dsa is broken, since a broken verifier must not authorise
spends. It is the wrong tool to pause adoption. Recommended split, not
implemented here:

- **Pause new adoption**: refuse the first use of a Falcon-512 key (storing it
  on an account or a session) while keys already stored keep signing. A
  second bool beside the switch.
- **Disable verification**: the current switch. Users recover when GovDAO
  re-enables it after a fix, or, if Falcon-512 is abandoned, through a key
  rotation such as the one sketched in #6537's
  `pr6537_pq_account_migration.md`, which does not exist yet. For a strict
  2-of-2 hybrid, freezing is the honest outcome: an account that only needs
  the curve key to spend was never protected by the Falcon leaf.

### Review point 4: derivation domains

Implemented: `falcon512.GenPrivKeyFromSecret` hashes the domain string
`gno.land/tm2/crypto/falcon512/v1` before the secret, so one mnemonic-derived
secret never gives the ed25519 and Falcon-512 keys the same seed, with a
regression test. A future gnokey keyring entry type should derive the Falcon
seed on its own path (its own HD purpose or a domain-tagged KDF output), never
from the bytes that seed the curve key.

## Alternatives considered

- **Enforce the hybrid in code now**: above, left to review.
- **An allow-list of key types in auth params**: a governance mistake could
  lock out ed25519 and secp256k1 accounts. A single bool for the one new type
  cannot touch existing keys.
- **Do nothing until the Committee exists**: leaves no PQ option meanwhile.

## Consequences

- Line 156 holds at merge: the code is inert on any chain whose governance has
  not enabled it.
- Lines 131 and 166 remain a reviewer decision, weighed against a standard
  that is not yet final.
- `TestAppHashCrossrealm38` is repinned: two new keys under `auth:p`.
