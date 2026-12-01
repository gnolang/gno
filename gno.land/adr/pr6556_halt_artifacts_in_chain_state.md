# ADR: A halt proposal can record the release's artifacts in chain state

## Context

A coordinated upgrade is voted as two node params, `node:p:halt_height` and `node:p:halt_min_version`, written by `r/sys/params.NewSetHaltRequest` (`pr5368_govdao_halt_height.md`). Anyone can read them over ABCI. The artifacts the chain resumes with, the image digest and the binaries' checksums, exist only in the upgrade ledger (`misc/deployments/<chain>.gno.land/upgrades.json`), which is written by hand once the chain runs the release (`pr6381_ledger_entry_after_upgrade.md`), after the halt.

An operator, or a tool that switches releases at a halt (GnoVisor or any tool of that kind), therefore learns the version from the chain and has to resolve it to an artifact itself: a tag lookup on the registry, then a signature check. #6239 asks for the chain to be its own upgrade ledger and suggests carrying the digests in the halt proposal.

Since `pr6429_publish_releases_early.md`, a final release is published before its halt proposal is created, so its digests are known when governance votes.

`nodeParamsKeeper.WillSetParam` panics on any `node:p:` key it does not know, so a new key cannot be written until the node accepts it.

## Decision

1. Two node params record the release a halt resumes with:
   - `node:p:halt_image` (`string`): `""`, or `vX.Y.Z@sha256:<64 lowercase hex>`, the digest of the release's multi-platform image index.
   - `node:p:halt_binaries` (`[]string`): `<os>/<arch>=vX.Y.Z@sha256:<64 lowercase hex>`, the sha256 of each release binary; at most 16 entries, one per platform, all naming the same version. An empty list clears it.

   `WillSetParam` checks these formats. The version must be a release tag exactly as pushed, at most 64 bytes: no build metadata, not betanet's `chain/gnolandX.Y`, which no published artifact carries. Each platform part is 1 to 16 lowercase letters and digits. The bounds keep the longest list (2,735 bytes joined) under the 4,096-byte limit `chain.Emit` puts on an event attribute.
2. Each value names its version. A later halt that writes only `halt_height` and `halt_min_version` (`NewSetHaltRequest`, its cancel included, or the generic factories) leaves the previous artifacts in place. When that halt names another version, the stale values no longer match `halt_min_version`, and a reader uses a value only when the two are equal. When it names the same version, the values stay in force until cleared (Consequences).
3. `r/sys/params.NewSetHaltWithArtifactsRequest(cur, height, minVersion, image, binaries)` sets all four keys in one proposal and emits `set_halt` with `image` and `binaries` attributes next to `height` and `min_version`. It checks every value against the node's rules when the proposal is created, and refuses artifacts that do not name `minVersion`: a voted proposal is not refused for its values (the node still checks the height against the chain when it executes), cannot record a mismatch, and its description, which lists the values, carries no free text from them. The realm cannot import the node's code, so it repeats the rules; `halt_cases_test.gno`, generated from the node's test cases, makes `gno test` fail when, on any case of the node's tables, the realm accepts a value the node refuses or the reverse. It proves agreement on those cases, not equivalence of the two checks: a new node rule needs a new case. `height == 0` cancels: it clears all four keys and takes no other argument. `NewSetHaltRequest` is unchanged.
4. The node does not enforce the digests. The restart gates keep using `halt_min_version` only, and writing an artifact key asks for no flush point, since no node logic reads it.

## Alternatives considered

- **A new realm, `r/sys/upgrades`, holding the history.** Only `r/sys/params` can read or write chain params (`gnovm/stdlibs/sys/params/params.go`). A halt callback in an updated `r/sys/params` could set the params and record the entry in `r/sys/upgrades` in the same transaction, but a live chain keeps the `r/sys/params` of its genesis, so there the record would be a second proposal that can drift from the params. Params also give node code and ABCI readers typed access with no realm call. It remains a way to add history later, on top of these keys.
- **An off-chain check (`upgrades verify --remote`) comparing the ledger with the params.** No consensus change, but the digests stay off chain.
- **Unversioned values (a bare digest).** Shorter, but a stale digest left by a later halt would look current.
- **Have the node check its own binary against `halt_binaries` at restart.** A node cannot reliably hash the binary it runs from (containers, wrappers, rebuilt binaries for the same tag), and refusing to start on a mismatch would turn a bookkeeping error into a stopped validator. Left to the tooling that fetches the artifact.
- **One key holding everything (a JSON string).** Needs a JSON parser in the validation path and gives readers no typed access. Two keys follow the ledger's `image` and `binaries` without copying them: the ledger stores an image as `{ref, digest}` and binaries as download URLs carrying `?checksum=`, while the chain stores only the version and the digest. Tools rebuild the image reference (`ghcr.io/gnolang/gno/gnoland:<version>`) and the release URL pattern themselves.

## Consequences

- The new keys are a change to what a transaction can do: on a binary without them, a proposal that writes one fails at execution, deterministically, on every node. They are usable from the release that carries this change on, which must ship as a coordinated upgrade, never as a rolling release: while old and new binaries both run, such a proposal would fail on some nodes and succeed on others. Replaying past transactions with this binary stays safe in both upgrade paths. In block sync, the ledger contract (UPGRADES.md) has blocks before the halt replayed by the earlier binaries, never by this one, which would accept a write those binaries refused. In a hardfork through genesis replay, the new binary does replay history, but it skips every transaction the export marks `metadata.Failed` (`gno.land/pkg/gnoland/app.go`; `gnogenesis fork` sets it from the source chain's DeliverTx result), and a write to these keys can only have failed there. Within these two procedures no existing chain's app hash changes; the node has no activation height, so running this binary over pre-activation blocks outside them is unsafe if any of those blocks tried to write one of the keys (not audited here). The release that adds the keys cannot record its own artifacts, since the binaries it replaces refuse them: the first halt that can carry artifacts is the next one.
- The formats are part of the protocol once released. A chain keeps the `r/sys/params` of its genesis, so its helper checks values with the rules of that release; a later node may accept more than those rules, never less, or proposals the helper creates would fail when they execute. The agreement test covers the current helper and node only.
- On a live chain, `r/sys/params` is the code deployed at genesis and is not replaced by this change. There, the keys are written with `NewSysParamStringPropRequest` / `NewSysParamStringsPropRequest`, one proposal per key, until the realm is updated; `NewSetHaltWithArtifactsRequest` exists on chains whose genesis includes it. Those generic proposals describe only the key, so voters read the value in the transaction that created the proposal.
- The node does not check that the artifacts name `halt_min_version`: on mainnet the three proposals execute separately and in any order, so a mismatch can be recorded. Readers ignore a value whose version differs, which is safe but silent; with the generic factories, matching the versions is a check voters make before they vote (UPGRADES.md).
- The digest is a label governance votes on; nothing on chain ties it to the version it names. Tooling verifies the artifact's signature and provenance from the release workflow as before: the recorded digest names what governance voted for, it does not replace those checks.
- A halt rescheduled for the same version with `NewSetHaltRequest` finds the artifacts recorded earlier still matching. Withdrawing them takes a cancel through `NewSetHaltWithArtifactsRequest` (height 0) or the generic factories.
- No history: each halt overwrites the keys, as it does `halt_height`. Past halts stay in the ledger.

- `misc/govdao-scripts/set-halt.sh` and `misc/release/cut-release.sh` do not write the new keys yet.

## Open questions

These are for review; the answers may change the shape of this change.

1. **A fix cut after the vote.** A higher patch promoted in place of the voted release still passes the `halt_min_version` floor but does not match the recorded digests. Either governance votes again (and an exact record needs a manual path for a fix found after the halt, when no vote can run), or tooling accepts a higher patch of the same release signed by the release workflow, which makes the record advisory for patches. Neither is chosen here.
2. **Mainnet in one proposal.** With the deployed `r/sys/params`, a halt with artifacts takes three proposals (halt, image, binaries), and the generic ones do not show their value. Options: a single key, so one generic proposal carries all the artifacts; or replacing `r/sys/params` in a coordinated upgrade.
3. **Binding the record to a halt.** The version in each value tells a record for another version apart, not a record from an earlier halt for the same version. A record could name its halt height, or the helper could clear the artifacts on every halt it writes (new chains only).
4. **One manifest instead of per-artifact values.** The release could publish a canonical manifest (version, commit, image digest, binary checksums), signed by the release workflow, and the proposal record only its sha256. One key, one value to read in a vote, and the format of the manifest can change without a node change.
5. **History.** Params hold the current halt only. A history realm, or an ABCI view over executed halt proposals, would make `upgrades.json` a mirror, as #6239 asks; this change is a first step towards it, not the ledger itself.
