# ADR: Lazy block-node rebuild with a node-local persisted AST cache

Status: draft — for discussion, no implementation yet.

## Context

GnoVM state has four kinds of code/data artifacts with different persistence
strategies:

| Artifact | Backend key | Persisted? | Written |
|----------|-------------|------------|---------|
| Source (`MemPackage`) | `pkg:` / `pkgidx:` | yes | addpkg |
| Objects (runtime state) | `oid:` | yes | realm finalization, every tx |
| Declared types | `tid:` | yes | addpkg |
| Block nodes (preprocessed AST) | `node:` (read path only) | **no** | — |

Block nodes (`PackageNode`/`FileNode`) are derived data: `SetBlockNode`
(store.go) only fills the in-memory `cacheNodes`; the backend write is a
commented-out TODO ("implement copyValueWithRefs() for Nodes"), and the
`node:` read path in `GetBlockNodeSafe` is dead because nothing writes those
keys. Instead, at every node start the vm keeper runs
`PreprocessAllFilesAndSaveBlockNodes` (machine.go): iterate **all** stored
MemPackages, re-parse, re-predefine, re-preprocess, refill the cache. The
keeper marks this as temporary: "for now, all mem packages must be re-run
after reboot. TODO remove this, and generally solve for in-mem garbage
collection and memory management across many objects/types/nodes/packages."

Two costs grow with total deployed code, without bound:

1. **Boot latency** — O(all packages) parse+preprocess at every restart
   (validator downtime on upgrades and crash recovery).
2. **Resident memory** — `cacheNodes` must hold every package's full AST in
   RAM forever, because the only way to rematerialize a single node is to
   re-preprocess its whole package. Nothing is evictable, so AST memory is
   O(all deployed code) instead of O(working set).

A third, smaller concern follows from any lazy scheme: rebuilding a cold
package during block execution is an unmetered CPU spike (see Liveness
below).

## Decision

Remove the boot-time full pass. Block nodes become **lazily rebuilt from
source on first touch, backed by a node-local persisted AST cache**:

1. **Lazy rebuild (correctness backbone).** On a `cacheNodes` miss, re-parse
   and re-preprocess the single missing package from its stored MemPackage —
   the same derivation boot does today, moved to first use. This path is the
   permanent fallback: the node must behave correctly with the cache absent,
   corrupt, or deleted.
2. **Node-local persisted cache (performance layer).** Preprocessed nodes are
   serialized (`copyNodeWithRefs`/`fillNode`, the store.go TODO) into a local,
   **non-consensus** store. Entry key: `(AST-format version, pkgPath,
   MemPackage content hash)`. Write-through at the two points where
   preprocessing naturally happens, always after commit, always async:
   - **addpkg**: DeliverTx records "packages preprocessed this block";
     Commit success flushes them to the cache. Never write mid-tx — a
     rolled-back addpkg must not leave a cache entry for a package that does
     not exist on chain.
   - **lazy rebuild**: read-through fill; each package's rebuild cost is paid
     at most once per cache lifetime.
   - optional **background prewarm** after boot/upgrade for hot packages.
3. **Bounded RAM.** `cacheNodes` becomes an LRU bounded by estimated bytes;
   eviction is safe because the reload path (cache hit or source rebuild)
   always exists. The bound is a target, not a hard cap: packages an
   in-flight tx has touched stay pinned until it ends, so one tx may overshoot.

The cache is regenerable and deletable at any time; deleting it degrades the
node to pure lazy rebuild, never to incorrect behavior. Source (`pkg:`)
remains the only canonical representation of code.

### Consensus invariant: AST acquisition is invisible

Whether a node's AST came from fresh addpkg preprocessing, lazy rebuild, or
cache deserialization must be undetectable in consensus. Concretely:

- **Zero gas.** Lazy rebuild reads the MemPackage through
  `baseStore.Get(gctx, ...)`, which charges ReadCostFlat + per-byte to the
  *current tx's* meter. A cold node would charge a tx more than a warm node —
  a consensus split. The rebuild path must run with a detached/nil
  `GasContext` for all its store reads. (Deploy-time preprocessing at addpkg
  keeps charging the deployer, as today; only *re*-derivation is free.)
- **Zero allocator charge.** Rebuild allocations must not count against the
  tx's `maxAllocTx` allocator, or a cold node aborts a tx a warm node
  executes. Rebuild uses a node-level unmetered allocator.
- **Identical results.** Enforced by the differential gate below, not by
  care.

### Correctness of the serialization layer

Lazy rebuild inherits its correctness from the existing boot path. The new
risk is concentrated in node serialization:

- **Type identity re-linking**: `constTypeExpr.Type` and attribute-held types
  embed `*DeclaredType` pointers that must resolve to the same canonical
  instances `GetType(tid)` returns — serialize as `RefType`, re-link on load
  (the node analog of `fillTypesOfValue`).
- **Cycles**: parent-block pointers, recursive types — collapse to
  `Location`/TypeID refs, restore on load.
- **Post-preprocess static state**: `StaticBlock` values, const-folded
  `ConstExpr`s, `ATTR_TYPEOF_VALUE` and friends must round-trip exactly;
  anything silently dropped changes execution.

### Verification gates (CI)

- **Differential round-trip**: for every package in stdlibs, examples, and
  test fixtures: preprocess-from-source vs cache-round-trip, compare deep
  structure (or re-serialized bytes).
- **Cold ≡ warm**: run the same tx sequence on a cold-cache node and a
  warm-cache node; assert identical gas per tx and identical app hash per
  block. This is the regression gate for the consensus invariant.
- Full filetest/txtar suites in three modes — eager boot (today's behavior,
  kept behind a flag), lazy-cold, lazy-warm — with identical outputs.
- Restart txtars covering: genesis → restart (cache warm), cache deleted →
  restart (pure lazy), corrupted cache entry → rebuild fallback.

### Robustness

- **Never trust the cache**: any decode failure, format-version mismatch, or
  content-hash mismatch is a miss — delete the entry, rebuild from source.
- **Concurrency**: a rebuild lands in the caller's transaction overlay and
  reaches the shared `cacheNodes` only when a delivered tx commits. A query
  may read an old height or race a redeploy, so a per-path share would
  publish the wrong source; until a tx warms a package, queries rebuild it
  each time. Any sharing (singleflight, the cache) must key on content hash.
- **Liveness (not consensus)**: first-touch CPU spikes are gameable by txs
  touching many large cold packages. Mitigations: the cache itself,
  background prewarm, metrics. Gas does not bound this: one cheap call
  rebuilds a whole package and its imports, so the cost of a first touch
  is unpriced.
- **Escape hatch**: the eager-boot path stays behind a config flag for at
  least one release; "rm the cache dir" must always be a safe operation.
- **Disk GC**: prune entries from stale format versions so upgrades don't
  leak disk.
- **Non-chain consumers**: `gno test`, txtar runners default to cache-off;
  gnodev may opt in (content-hash keying makes hot-reload safe
  automatically).

### Observability (required, phase 0)

Via the existing tm2 telemetry package:

- Boot: time-to-ready plus per-phase breakdown (cache open, stdlib warmup,
  stdlib typecheck).
- Cache: hit / miss / rebuild / eviction / decode-failure counters; rebuild
  duration histogram; first-touch tx latency.
- Memory: `cacheNodes` resident-bytes gauge and entry count; cache disk size.
- A measured **baseline before any work** (current boot time and AST memory
  on a mainnet-like package count) so each phase's win is provable.

## Phasing

Each phase is independently shippable:

- **Phase 0 — baseline + telemetry.** Also de-risks scoping: if boot is
  dominated by the stdlib *typecheck* loop rather than preprocessing, the
  plan changes.
- **Phase 1 — lazy rebuild.** Remove the boot full pass behind a flag;
  detached-gas/detached-allocator rebuild path; singleflight; cold≡warm CI
  gate. No serialization yet — this alone delivers the boot-speed win.
- **Phase 2 — persisted cache.** The `copyNodeWithRefs`/`fillNode` layer,
  write-through at addpkg-commit and rebuild, differential round-trip tests.
  Highest-risk item; gets its own design review.
- **Phase 3 — bounded memory.** LRU eviction, background prewarm, dashboards.

Phase 2 is roughly 80% of the engineering risk (the node serializer) for
gains that only matter at scale (first-touch latency, memory eviction);
Phase 1 is cheap and stands alone. Build 1, measure against the phase-0
baseline, and let the numbers justify 2 and 3.

## Alternatives considered

- **Persist block nodes as chain state** (the original `node:` design implied
  by the commented-out `SetBlockNode` write): rejected. It stores code twice
  (preprocessed ASTs are much larger than source, in every node and every
  state snapshot, forever, for fully derivable data); and if node loads/writes
  are gas-metered, the amino size of the AST becomes consensus-critical — any
  change to preprocessing output or node layout changes gas across the
  network, requiring coordinated migrations for internal representation
  changes. Types earn their `tid:` records because value decoding must
  resolve TypeIDs with no interpreter running; block nodes have no analogous
  requirement — they are only loaded by location, and the location's source
  is in the store.
- **Keep eager boot, only add eviction**: eviction without a reload path is
  unsound, and the reload path *is* the lazy rebuild — so this is a strict
  subset of the decision that still pays O(all packages) at every boot.
- **Lazy rebuild only, never persist (stop after phase 1)**: viable, and the
  plan is deliberately structured so this is a legitimate stopping point if
  phase-0/1 numbers show first-touch spikes and memory pressure don't bite at
  realistic scale. The persisted cache is justified only by measurement.
- **Prewarm-everything in background at boot (no laziness)**: hides the
  latency but keeps O(all packages) CPU per restart and unbounded memory;
  doesn't address resident memory at all.

- **Chain-wide cap on total deployed code**: rejected. No principled value
  exists (too small ends growth, too large protects nothing) and it is a
  consensus change; stored code is priced by gas and storage deposit
  instead. This ADR bounds resident memory by the working set, not the total
  stored on chain.

## Consequences

- Node boot becomes O(1) in deployed-code size (plus optional bounded stdlib
  warmup); AST resident memory becomes O(working set) with a configurable
  bound.
- A new node-local artifact (the AST cache) exists outside consensus state:
  operators can delete it freely; it never appears in state sync or
  snapshots; disk cost is roughly the code footprint again, prunable.
- The first tx to touch a cold, uncached package pays a latency (not gas)
  spike; bounded by addpkg-time limits and amortized by write-through and
  prewarm.
- New invariants that must hold permanently: rebuild path charges no gas and
  no tx allocation; cache never influences execution results. Both are
  CI-gated (cold≡warm gate, differential round-trip gate).
- The eager-boot flag and the pure-lazy degradation path must be maintained
  until the cache has soaked in production.
