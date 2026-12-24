# Shallow value loading

## Context

Reading a pointer currently prepares its reachable heap-item chain. A single
variable read can therefore do unbounded work and exhaust the Go stack even
when the program never dereferences that pointer.

## Decision

Separate address selection from value reads. Filling a slot loads its immediate
reference and links pointer addresses without reading their targets. Dereferencing
with a store reads one target slot. Heap wrappers are unwrapped explicitly by
consumers. Readonly checks retain the transitive ownership verdict, normalize
stored references, and walk heap items iteratively. The initial pointer check
adds no gas. Each additional pointer step prepays gas before loading or checking
ownership, including revisits. Borrow receiver selection stays immediate.
Brent cycle detection uses constant scratch space and can execute up to about
three times the distinct heap-item count on a cycle. Every executed step after
the free first step is charged. Owners stay unchanged during the walk.

Detached realm copies also load their immediate struct through the transaction
store, so copying a reloaded realm works with shallow loading.

Finalization deletes orphaned objects from the store while a returned value
can still reach them in memory, and shallow loading leaves their children as
refs. Deletion already loads each child of a deleted object, so it now swaps
those refs in the deleted parent for the loaded objects. A pointer a call
returns directly to an object it orphaned stays readable and printable, as it
was when reads loaded eagerly. A pointer inside a returned value copy, such as
a struct field, still holds a ref to the deleted object and fails to load. This
matches the behavior before this change.

Child-object walks skip only the preprocessor's process-global origin
placeholder, whose ObjectInfo must not change. A per-tx origin realm stored by
user code is counted in both incRef and decRef, so its refcount no longer
depends on whether a pointer to it is linked. The previous shape-based skip
fired only on linked pointers, which leaked a stored origin held by a copied
struct, underflowed its refcount on clear, and freed it while another variable
still named it. State written by an older binary can hold nested origin
pointers that were never counted, and clearing one fails as before.

Printers load pointer targets lazily through the store, within the existing
seen/depth bound. These reads use normal store metering. Machine output and
wrapped transaction/query results carry the store into the shared printer;
storeless debug strings can only render already loaded values. Store loads while
rendering allocate through the transaction allocator and can trigger GC.

The step price covers the worst buildable in-memory layout, including strided
and shuffled links near the transaction allocator limit. Calibration evidence
and the conservative treatment of memory latency are in
[`readonlystep_bench_m5_arm64.txt`](../cmd/calibrate/readonlystep_bench_m5_arm64.txt).
Cold persisted items already pay store-read and decode gas.

## Alternatives considered

An iterative eager walk bounds the stack but still walks unused chains. A
memoized filled flag needs transitive invalidation after mutation. Per-visit gas
on eager fill charges unnecessary work without removing it. Shallow loading
separates the cost of reading a value from explicitly traversing its targets.

## Consequences

Plain reads and Deref use constant work and stack space with respect to chain
length. Each explicit dereference prepares one step and cycles remain valid.
A write or conversion through a pointer runs the readonly check, which walks the
heap-item chain at metered per-step cost. This O(chain) gas cost is a known
limitation for follow-up work. The walk uses constant stack and scratch space.
Existing transactions change gas, out-of-gas locations and store-read order. Pointer-chain reads and
printing cost less because unused targets stay unloaded, while writes and conversions pay `OpCPUSlopeReadonlyStep` per heap-item step after the first.

This is consensus-breaking and requires a MINOR release with a coordinated upgrade at a halt height.
Follow [RELEASING](../../RELEASING.md#coordinated-upgrades), with a GovDAO halt proposal setting `halt_min_version` and validators restarting on the new binary.
Object decoding still costs time proportional to object size.

## Out of scope

Map index restoration, GC and finalization traversal, composite key generation,
copy, equality and DeepFill need separate resource-bounding work. This change
does not claim stack safety for those operations or arbitrary native graphs.

## Known follow-ups

- Store loads during readonly checks or printing can trigger GC while popped operands or keeper result values live only in Go, so the recount may miss them.
- Finalization walks (`incRefCreatedDescendants`, `decRefDeletedDescendants`, `saveUnsavedObjectRecursively`) and the GC visitor still recurse once per link.
- Readonly checks walk the whole heap-item chain. After `x := foreignPtr; p := &x`, `*p = nil` is refused while `x = nil` is allowed. Limiting checks to the first step changes write authority and needs separate security review.
