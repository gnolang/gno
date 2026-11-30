# ADR: A halt proposal can record the release's artifacts in chain state

## Context

A coordinated upgrade is voted as two node params, `node:p:halt_height` and `node:p:halt_min_version`, written by `r/sys/params.NewSetHaltRequest` (`pr5368_govdao_halt_height.md`). Anyone can read them over ABCI. The artifacts the chain resumes with, the image digest and the binaries' checksums, exist only in the upgrade ledger (`misc/deployments/<chain>.gno.land/upgrades.json`), which is written by hand once the chain runs the release (`pr6381_ledger_entry_after_upgrade.md`), after the halt.

An operator, or a tool that switches releases at a halt (GnoVisor or any tool of that kind), therefore learns the version from the chain and has to resolve it to an artifact itself: a tag lookup on the registry, then a signature check. #6239 asks for the chain to be its own upgrade ledger and suggests carrying the digests in the halt proposal.

Since `pr6429_publish_releases_early.md`, a final release is published before its halt proposal is created, so its digests are known when governance votes.

`nodeParamsKeeper.WillSetParam` panics on any `node:p:` key it does not know, so a new key cannot be written until the node accepts it.

## Decision

1. Two node params record the release a halt resumes with:
   - `node:p:halt_image` (`string`): `""`, or `vX.Y.Z@sha256:<64 lowercase hex>`, the digest of the release's multi-platform image index.
   - `node:p:halt_binaries` (`[]string`): `<os>/<arch>=vX.Y.Z@sha256:<64 lowercase hex>`, the sha256 of each release binary; at most 32 entries, one per platform, all naming the same version. An empty list clears it.

   `WillSetParam` checks these formats. The version must be a release tag exactly as pushed: no build metadata, not betanet's `chain/gnolandX.Y`, which no published artifact carries.
2. Each value names its version. A later halt that writes only `halt_height` and `halt_min_version` (`NewSetHaltRequest`, or the generic factories) leaves the previous artifacts in place; their version then differs from `halt_min_version`, and a reader trusts a value only when the two are equal.
3. `r/sys/params.NewSetHaltWithArtifactsRequest(cur, height, minVersion, image, binaries)` sets all four keys in one proposal and emits `set_halt` with `image` and `binaries` attributes next to `height` and `min_version`. It refuses artifacts that do not name `minVersion`, so one proposal cannot record a mismatch. `height == 0` cancels: it clears all four keys and takes no other argument. `NewSetHaltRequest` is unchanged.
4. The node does not enforce the digests. The restart gates keep using `halt_min_version` only, and writing an artifact key asks for no flush point, since no node logic reads it.

## Alternatives considered

- **A new realm, `r/sys/upgrades`, holding the history.** Only `r/sys/params` can read or write chain params (`gnovm/stdlibs/sys/params/params.go`), and a GovDAO executor runs only when called from `r/gov/dao`, so one proposal cannot both set the halt and record it elsewhere: the record would be a second vote that can drift from the params. It remains a way to add history later.
- **An off-chain check (`upgrades verify --remote`) comparing the ledger with the params.** No consensus change, but the digests stay off chain.
- **Unversioned values (a bare digest).** Shorter, but a stale digest left by a later halt would look current.
- **Have the node check its own binary against `halt_binaries` at restart.** A node cannot reliably hash the binary it runs from (containers, wrappers, rebuilt binaries for the same tag), and refusing to start on a mismatch would turn a bookkeeping error into a stopped validator. Left to the tooling that fetches the artifact.
- **One key holding everything (a JSON string).** Needs a JSON parser in the validation path and gives readers no typed access; two keys mirror the ledger's `image` and `binaries`.

## Consequences

- The new keys are a change to what a transaction can do: on a binary without them, a proposal that writes one fails at execution, deterministically, on every node. They are usable from the release that carries this change on. Blocks before that release replay with their own binaries, so no existing chain's app hash changes.
- On a live chain, `r/sys/params` is the code deployed at genesis and is not replaced by this change. There, the keys are written with `NewSysParamStringPropRequest` / `NewSysParamStringsPropRequest`, one proposal per key, until the realm is updated; `NewSetHaltWithArtifactsRequest` exists on chains whose genesis includes it.
- No history: each halt overwrites the keys, as it does `halt_height`. Past halts stay in the ledger.
- A fix cut after the vote (a higher patch promoted in place of the voted release) still passes the `halt_min_version` floor but does not match the recorded digests. Either governance votes again, or tooling accepts a higher patch of the same MINOR signed by the release workflow, with the recorded digests as the reference. This is open in #6239.
- `misc/govdao-scripts/set-halt.sh` and `misc/release/cut-release.sh` do not write the new keys yet.
