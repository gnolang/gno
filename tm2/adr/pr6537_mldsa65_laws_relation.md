# PR #6537: ML-DSA-65 accounts and the quantum roadmap in docs/LAWS.md

## Context

`docs/LAWS.md` (lines cited at upstream master `67e7dbf08`) holds an advisory
"Quantum Proof Cryptography Roadmap" and a binding rule on new cryptographic
primitives. `docs/CONSTITUTION.md:1442` commits gno.land to quantum-proof
readiness for accounts and validators and defers to the Laws, and
`CONSTITUTION.md:1449` requires the Cryptography Committee's approval for
new primitives. A reviewer should be able to see, clause by clause, what this
PR implements, what it does not claim, and where it conflicts.

## Approval status

**Approval status: pending Cryptography Committee sign-off.** No Committee
has reviewed ML-DSA-65, circl v1.6.1 or this integration. Record of the
decision, once it exists: _(Committee decision link, date, scope: ML-DSA-65
primitive, circl version, hybrid-only or standalone)_. Until that line is
filled, no gno.land GovDAO proposal should set `mldsa65_enabled`.

## Decision

This PR claims one thing: an opt-in account key type that does not rest on
ECDLP. It does not claim to implement any milestone of the roadmap, and it
needs Cryptography Committee approval before it is enabled on gno.land.

That last condition is enforced by the code, not left to process. Three auth
params, all false by default and false for any params stored or exported
before they existed, separate adoption from verification:

| Param | Governs | While at its default |
|---|---|---|
| `mldsa65_enabled` | **Adoption**: binding a key that is or holds an ML-DSA-65 key to an account (its first tx, genesis replay) or creating one as a session key | No such key enters state |
| `mldsa65_standalone_allowed` | **Shape at adoption**: whether a key ML-DSA-65 signatures alone can satisfy is adopted | Hybrid-only: a key is adopted only if every way to meet its threshold needs both an ML-DSA-65 signature and a curve signature |
| `mldsa65_verify_halted` | **Verification**: the emergency stop | ML-DSA-65 signatures verify for every bound key |

Adoption is checked by `auth.CheckMLDSA65Adoption`, in the ante handler where
a master account's key is bound and in `MsgCreateSession`. Verification is
checked in `DefaultSigVerificationGasConsumer`, before any verification gas,
for the key carried in a signature, a stored key, a session key and every
multisig constituent (signed or not while halted). Adoption is never checked
again once a key is bound, so pausing adoption, or disallowing standalone
keys after allowing them, strands no account and no session.

A chain sets them at genesis through its auth params, or later through GovDAO
proposals built with `r/sys/params.NewSysParamBoolPropRequest("auth", "p",
"<name>", <bool>)`; the auth keeper rejects any value that is not a bool. On
gno.land the intended sequence is: the Committee rules on ML-DSA-65 and circl
(see Approval status), then GovDAO passes `mldsa65_enabled = true`, leaving
`mldsa65_standalone_allowed` false.

### First activation is hybrid-only

This PR is a hedge: the point is that an ECDLP break does not open the
account, not that ML-DSA-65 replaces the curve. `LAWS.md:131` and `:166` ask
for the new key to be strictly additive for 5 and 7 years. So the default,
`mldsa65_standalone_allowed = false`, enforces that shape at adoption:
`auth.SatisfiableByMLDSA65Only` and `auth.SatisfiableWithoutMLDSA65` walk the
multisig tree, and a key is refused when ML-DSA-65 leaves alone, or curve
leaves alone, can reach its threshold. Signing is monotone, so this is exactly
"every set of signers that satisfies the key holds at least one ML-DSA-65 leaf
and at least one curve leaf". A 2-of-2 of a curve key and an ML-DSA-65 key
passes; a standalone ML-DSA-65 key, a 1-of-2 of either, a 2-of-3 with two
ML-DSA-65 leaves, or a 2-of-3 with two curve leaves do not: the last one holds
an ML-DSA-65 key that no signature needs, so an ECDLP break would open it
(`TestAnteHandlerMLDSA65CurveOnlySubsetRefused`). Admitting the standalone
form is a separate, later GovDAO act, after the Committee rules on it; it
waives the whole shape check, both directions, since a key the curve leaves
alone satisfy is then no weaker than a plain curve key.

### Pausing adoption and recovering

- **Pause new adoption**: GovDAO sets `mldsa65_enabled = false`. No new
  ML-DSA-65 key is bound and no new session uses one. Bound keys keep
  signing, so existing hybrid and standalone accounts lose nothing.
- **Leave voluntarily**: there is no rotation message (see the migration
  ADR), so an owner who wants out sends the funds from the hybrid address to
  a classical one, signing with both halves as usual. That works for as long
  as verification is not halted.
- **Halt verification**: GovDAO sets `mldsa65_verify_halted = true`. Every
  account that needs an ML-DSA-65 signature is frozen, its funds untouched,
  until the stop is lifted. This is for a fault that makes verification
  itself unsafe for the chain, such as a circl bug that panics or that two
  builds disagree on. It is not the answer to a cryptanalytic break of
  ML-DSA-65 alone: a hybrid still needs its curve signature, so it is as safe
  as a classical account, and with hybrid-only adoption there is no
  standalone account to protect. The sequence for a break: pause adoption,
  announce, let owners move funds while verification is on, and halt only if
  verification itself is the problem.
- **The halt is one-sided on purpose**: there is no switch for the curve
  side. A break of ECDLP is the case this PR hedges against, and a hybrid
  already survives it, because its ML-DSA-65 signature is still required.
  Halting curve verification would freeze those hybrids, which are the safe
  accounts, and every classical account and validator with them. Classical
  accounts are protected by migrating them, which is the migration ADR's
  scope, not by a switch here.
- **Recovering a halted account**: lift the halt once a fixed binary ships.
  If verification can never be trusted again, a binary upgrade can let a
  hybrid sign with its curve leaves alone from a set height; that is consensus
  work for a later PR, and it is only safe for hybrids, which is one more
  reason first activation is hybrid-only.

### Coordinated rollout

The mainnet release blocker is the binary upgrade itself, not the switches.
The amino registration in `tm2/pkg/std/account.go` takes effect as soon as a
binary carries it, whatever the params say: a tx carrying an ML-DSA-65 key
fails to decode on a binary without it, and decodes then fails the ante
handler on a binary with it. Both reject the tx, but with different results,
so a block holding such a tx has a different results hash on each version
(`TestMLDSA65RegisteredTxDecodesThenRefused`; the reviewer reproduced the
divergence locally). Making the registration lazy is not cheap: amino
registration is global and decoding happens before any params are read.

So shipping this is a coordinated, height-gated upgrade:

- Every validator moves to the new binary at one agreed height (governance
  halt height, then restart on the new binary), like any consensus change.
- A node that replays or syncs past that height must run a binary that has
  the registration; before it, any binary works, since no earlier block can
  carry an ML-DSA-65 key that decoded.
- The params stay at their defaults through the upgrade. Enabling adoption is
  a separate GovDAO act, after the Committee's approval.

Pre-ship checklist, on a testnet (Onyx) before mainnet:

- [ ] Snapshot restart: stop a node at the upgrade height, restart from its
  snapshot on the new binary, confirm the app hash and results hash match the
  other validators.
- [ ] Fresh-node sync: sync a new node from genesis across the upgrade
  height, switching binaries there, and confirm it reaches the tip with the
  same hashes.
- [ ] Mixed-version check: submit an ML-DSA-65 tx before the upgrade height
  and confirm the old binary's result is what the new binary replays.
- [ ] Params at default after the upgrade (`auth:p:mldsa65_enabled` false,
  `mldsa65_standalone_allowed` false, `mldsa65_verify_halted` false).
- [ ] Committee decision recorded in Approval status above.

Limits of the gate, stated so nobody reads more into it:

- The verification stop lives in `DefaultSigVerificationGasConsumer`, which
  gno.land wires (`gno.land/pkg/gnoland/app.go`). A tm2 app passing its own
  consumer must check `mldsa65_verify_halted` with `auth.ContainsMLDSA65`
  itself. The adoption check is in the ante handler and the session handler,
  whatever the consumer.
- A genesis whose signatures are not verified (`VerifyGenesisSignatures`
  false, including hardfork replay) is trusted as a whole, as today: its txs
  execute without any signature check, so the gate has nothing to refuse.
  Replay does not store a key the adoption rules refuse.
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
| 131-132 | New quantum-proof key systems must be strictly additive to the usual system until proven by industry for 5 years | **Enforced by default.** A standalone ML-DSA-65 account would replace the curve key instead of adding to it, so it is not adopted while `mldsa65_standalone_allowed` is false, the default. FIPS 204 was published in August 2024, so the 5 years end in 2029. Adopted keys are hybrids, such as a 2-of-2 `PubKeyMultisigThreshold` of a curve key and an ML-DSA-65 key (`TestAnteHandlerHybridMLDSA65Multisig`, `TestAnteHandlerMLDSA65CurveOnlySubsetRefused`, `TestCheckMLDSA65Adoption`, `TestMLDSA65SessionKeyAdoption`). |
| 136-148 | Validators: pluggable quantum-proof crypto in Tendermint2 with NT,LLC | Not addressed. `ValidatorParams.PubKeyTypeURLs` accepts ed25519 only. |
| 156-161 | New primitives or implementations need a GovDAO-approved Cryptography Committee | **Enforced as an activation gate. Approval pending** (see Approval status). No such committee has reviewed ML-DSA-65 or circl yet, so the type ships disabled (`mldsa65_enabled = false`) and no ML-DSA-65 key is adopted on a chain until its governance enables it. On gno.land that proposal is meant to follow the Committee's approval. The code holds the key type off; it cannot judge the review itself, so the order of the two acts is GovDAO's to keep. |
| 163-164 | A need not met by the existing software | Met: no key type today survives an ECDLP break. |
| 166-172 | When an old primitive is deemed insufficient, old and new keys both required for a 7-year testing period with bounties | **Shape enforced, programme not.** Hybrid-only adoption requires both keys, the shape this clause asks for. There is no bounty programme. |

## Alternatives considered

- **Accept the standalone form from the start**, leaving the hybrid to
  users. Simpler, but it contradicts lines 131 and 166 on the day it is
  enabled. Rejected: hybrid-only is the default, standalone is a later,
  separate governance act.
- **Check the hybrid shape at every signature** instead of at adoption.
  Rejected: disallowing standalone keys after allowing them would then freeze
  the accounts adopted in between.
- **One switch for adoption and verification** (the first version of this
  PR). Rejected after review: turning it off to stop new adoption also froze
  every existing ML-DSA-65 account.
- **An allow-list of key types** in auth params, in the style of
  `ValidatorParams.PubKeyTypeURLs`. More general, but it would have to list
  ed25519 and secp256k1 too, and a governance mistake there could lock every
  account out. Bools for the one new type cannot touch existing keys.
  Chosen: three bools, appended last in `auth.Params`.
- **Do nothing until the Committee exists.** Leaves no post-quantum option for
  any account in the meantime.

## Consequences

- Line 156 holds at merge: the code is present but inert on any chain whose
  governance has not enabled it, which is every chain by default.
- Lines 131 and 166 hold at first activation: only hybrids are adopted while
  `mldsa65_standalone_allowed` is false. Admitting the standalone form is an
  explicit exception for the Committee and GovDAO to grant.
- `TestAppHashCrossrealm38` is repinned: each new field, the cost and the
  three bools, is one more key under `auth:p`, stored even when false.
- Shipping is a coordinated, height-gated binary upgrade (see Coordinated
  rollout), whatever the params say.
- Nothing here advances the user-account roadmap's main mechanism, the
  hash-based recovery commit, nor the validator track. Those are the larger
  work, and the migration ADR sketches them.
