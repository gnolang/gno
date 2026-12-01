# ADR: Lazy block-node rebuild with a node-local persisted AST cache

Status: phase 1 proof of concept behind `VMKeeper.LazyBlockNodes` (off by
default); phases 2–3 are proposals.

## Context

Block nodes (the preprocessed AST) are derived and never persisted:
`SetBlockNode` only fills the in-memory `cacheNodes`. So every start runs
`PreprocessAllFilesAndSaveBlockNodes` over **every** stored package (a TODO
the keeper calls temporary). Two costs grow with total deployed code, without bound:

1. **Boot latency**: O(all packages) work on every restart.
2. **Resident memory**: every package's AST stays in RAM forever, since the
   only way to rebuild one node is to re-preprocess its package.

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
3. **Bounded RAM.** `cacheNodes` becomes a byte-bounded LRU; eviction is
   safe because a reload path always exists. Nodes an in-flight tx touched
   stay pinned, so the bound is a target.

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

### Serialization risks (phase 2)

Type pointers inside nodes (`constTypeExpr.Type`, attributes) must re-link
to the canonical `GetType(tid)` instances; parent-block pointers and
recursive types collapse to `Location`/TypeID refs; static state
(`StaticBlock` values, folded `ConstExpr`s, `ATTR_TYPEOF_VALUE`) must
round-trip exactly. Any decode failure or hash mismatch is a miss.

### Verification

- Eager vs lazy differential tests (in this PR): same gas, errors, results
  and state hash per tx, across restarts, redeploys, failed txs, old-height
  queries, height 0, concurrent queries, and out-of-gas boundaries.
- Phase 2 adds a round-trip gate (source vs deserialized, every stdlib,
  example and fixture) and a cold-cache vs warm-cache app-hash gate.
- Telemetry first: boot time per phase, cache counters, `cacheNodes` bytes.

### Liveness (not consensus)

One cheap call can rebuild a large cold package and its imports: an
unpriced CPU spike that gas cannot bound without breaking the invariant.
The cache and prewarm amortize it; eager boot stays the default until
measured.

## Phasing

- **0, baseline and telemetry** (if stdlib type checking dominates boot,
  the plan changes).
- **1, lazy rebuild** behind a flag (this PoC); delivers the boot-time win.
- **2, persisted cache**: the node serializer, most of the risk.
- **3, bounded memory**: LRU eviction, prewarm, dashboards.

Phase 1 stands alone; measurements must justify 2 and 3.

## Alternatives considered

- **Persist nodes as chain state** (the original `node:` design): stores
  code twice, in every snapshot, for derivable data, and makes AST size and
  layout consensus-critical. Types need `tid:` records to decode values;
  nodes have no such need.
- **Eager boot plus eviction, or prewarm everything**: both still pay
  O(all packages) per boot; eviction also needs the lazy reload path anyway.
- **Chain-wide cap on total deployed code**: rejected; no principled value
  exists and it is a consensus change. Code is priced by gas and storage
  deposit; this ADR bounds memory by the working set instead.

## Consequences

- Boot no longer scales with deployed code; AST memory follows the working
  set (phase 3). The first tx touching a cold package pays latency, not gas.
- The cache is a node-local artifact: never in state sync, safe to delete.
- New tm2 API: `BaseApp.LatestCommittedMultiStore`.
