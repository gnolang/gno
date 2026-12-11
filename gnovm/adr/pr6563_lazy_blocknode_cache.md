# ADR: Lazy block-node rebuild with a node-local persisted AST cache

Status: phases 1 and 3 behind `VMKeeper.LazyBlockNodes` and
`MaxCachedPackages` (off by default); phase 2 is a proposal.

## Context

Block nodes (the preprocessed AST) are derived and never persisted, so every
start runs `PreprocessAllFilesAndSaveBlockNodes` over **every** stored
package, and every package's AST then stays in RAM forever. Boot time and
memory both grow with total deployed code, without bound.

## Decision

Drop the boot-time pass; rebuild a package's nodes **from source on first
lookup**, later backed by a node-local persisted cache.
1. **Lazy rebuild (correctness backbone).** On a `cacheNodes` miss,
   preprocess just that package from its stored source: the boot derivation
   moved to first use. It stays the permanent fallback.
2. **Node-local cache (performance).** Serialize nodes into a local,
   **non-consensus** store keyed by `(AST format version, pkgPath, source
   content hash)`, written after commit: addpkg results on Commit (never
   mid-tx), lazy rebuilds read-through, optional prewarm.
3. **Bounded RAM.** `cacheNodes` keeps at most `MaxCachedPackages`
   packages, dropping the least recently used at block start; eviction is
   safe because lazy rebuild always brings a package back.

Deleting the cache only slows the node; source (`pkg:`) stays canonical.

### Consensus invariant: how a node got its AST is invisible

- **No gas, no allocator cap.** A rebuild charges nothing and never counts
  against the tx's allocation limit, or a cold node would fail a tx a warm
  node runs. Deploy-time preprocessing keeps charging the deployer.
- **Source from the last committed height**, never the caller's view: an
  uncharged read through a tx's cache would make its later reads free (a gas
  split). A package missing from the shared map is unchanged since boot, so
  that committed source is exactly what eager boot would have used.
- **Private until commit.** Rebuilt nodes land in the caller's overlay and
  reach the shared `cacheNodes` only when a delivered tx commits; queries
  and failed txs never share them. Any sharing (singleflight, the cache)
  must key on content hash, since a query may read an old height.

### Eviction (phase 3)

- **Unit: a package plus every cached package importing it**, directly or
  not. Their nodes point into it, so dropping it alone frees nothing and
  rebuilds a duplicate. A package's recency is the latest use in that group.
- **Only at block start** (`BeginBlocker`). Mid-block, a package redeployed
  in this block would rebuild from its older committed source; a test
  shows that split.
- **Only rebuildable packages**: source present at the last committed
  height. Stdlibs and `MsgRun` packages (no stored source) stay, and so
  does whatever they import.
- **Counted in packages, not bytes**; a byte bound waits on telemetry. A
  query holding a dropped node keeps using it; published nodes are sealed.

### Serialization risks (phase 2)

Type pointers inside nodes (`constTypeExpr.Type`, attributes) must re-link
to the canonical `GetType(tid)` instances; parent-block pointers and
recursive types collapse to `Location`/TypeID refs; static state
(`StaticBlock` values, folded `ConstExpr`s, `ATTR_TYPEOF_VALUE`) must
round-trip exactly. Any decode failure or hash mismatch is a miss.

### Verification

- Eager vs lazy differential tests (in this PR): same gas, errors, results
  and state hash per tx, across restarts, redeploys, failed txs, old-height
  queries, height 0, concurrent queries, out-of-gas boundaries, and a
  one-package budget that evicts between almost every block.
- Phase 2 adds a round-trip gate (source vs deserialized, every stdlib,
  example and fixture) and a cold-cache vs warm-cache app-hash gate.
- Telemetry first: boot time per phase, cache counters, `cacheNodes` bytes.

**Liveness (not consensus):** one cheap call can rebuild a large cold
package and its imports, an unpriced CPU spike; the cache amortizes it.

## Phasing

- **0, baseline and telemetry** (if stdlib type checks dominate, replan).
- **1, lazy rebuild** behind a flag (this PR); delivers the boot-time win.
- **2, persisted cache**: the node serializer, most of the risk.
- **3, bounded memory**: package LRU (this PR); prewarm, dashboards later.

## Alternatives considered

- **Persist nodes as chain state** (the original `node:` design): stores
  derivable data in every snapshot and makes AST layout consensus-critical.
- **Eager boot plus eviction, or prewarm everything**: O(all packages) per
  boot; eviction needs the lazy reload path anyway.
- **Chain-wide cap on deployed code**: a consensus change with no
  principled value; this ADR bounds memory by the working set instead.

## Consequences

- Boot no longer scales with deployed code; AST memory follows the working
  set. The first tx touching a cold package pays latency, not gas.
- The cache is a node-local artifact: never in state sync, safe to delete.
- New tm2 API `BaseApp.LatestCommittedMultiStore`; gno.land sets a `BeginBlocker`.
