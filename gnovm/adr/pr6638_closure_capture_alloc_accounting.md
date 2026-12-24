# Count closure captures against the allocation limit

## Context

`doOpFuncLit` copies each captured heap item into the new closure's
`Captures` slice, but it charged the allocator only for the `FuncValue`
itself, and `FuncValue.GetShallowSize` left the slice out of the GC recount
too. A chain of closures, each capturing the previous one, keeps every slice
alive for the rest of the transaction, so a transaction could hold Go heap
well past `maxAllocTx`. The per-capture CPU charge already in
place bounds this by gas, but not by the allocation limit.

## Decision

`doOpFuncLit` charges `allocFunc + allocTypedValue*len(captures)` through a
new `Allocator.AllocateClosure`, and `GetShallowSize` adds the same term, so
the live charge and the GC recount agree. Because the store charges a loaded
object by its shallow size, a closure read back from realm state is counted
the same way. The captured heap items are already charged where they were
allocated, so only the 40-byte slots are new.

We also considered counting the bytes without charging allocation gas. We
rejected it: every other VM allocation pays
allocation gas, and a separate reservation API would leave this one unpaid.

## Consequences

Creating a closure with captures costs slightly more allocation gas, and a
transaction whose live closures exceed `maxAllocTx` now fails with
`allocation limit exceeded`. Metered gas changes, so this is a consensus
change.
