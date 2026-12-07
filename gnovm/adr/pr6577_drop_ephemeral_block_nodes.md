# Keep MsgRun block nodes out of the shared node cache

## Context

MsgRun packages under `/e/<addr>/run` are not persisted, but their preprocessed block nodes are committed to the process-wide `cacheNodes` map, which is never evicted.

Since nodes are keyed by package path, file, and span, each new entry permanently increases validator memory usage. Any sender can exploit this to grow validator heaps at the cost of gas.

The cache also becomes inconsistent with restarted nodes, which rebuild it only from stored packages.

## Decision

Discard block nodes of ephemeral packages when committing the transaction store.

Nodes remain accessible during execution, preserving MsgRun behavior. At commit, they can be safely discarded because ephemeral packages cannot persist their functions or declared types, and `AddPackage` only accepts `/r/` and `/p/` paths.

This also covers genesis transactions without changing execution behavior.

## Alternatives considered

- **Skip saving nodes during MsgRun.** Execution reads these nodes back through the store within the same transaction, so MsgRun breaks.
- **Commit only nodes belonging to stored packages.** Requires additional store reads, while `/e/` is the only non-persisted package executed on-chain.
- **Bound or evict the node cache.** Stored package nodes cannot be rebuilt on demand. General cache eviction is tracked in gnolang/gno#812.

## Consequences

- MsgRun no longer causes unbounded growth of `cacheNodes`.
- Gas accounting and consensus state remain unchanged because cache commits consume no gas and block nodes live only in memory and were never part of the app hash.
