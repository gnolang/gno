# Copy a bound value receiver for each call

## Context

For `f := c.Next`, Go saves the value of `c` at the selector and passes
that value by copy on each call. In #6619, `Next` increments its receiver's
single integer field. Starting at 10, Gno printed `bound 11 12 10` because
both calls used the same saved struct. The same sharing affected deferred
calls. A direct call and an interface method value both printed `11 11 10`.

A pointer into a byte slice can refer to an element stored in the
array's byte buffer. Reading the pointer's raw slot missed that byte.
With `type B byte`, binding `f := p.Show` to a slice element holding 10
made `b == 10` false on both an ordinary call and a deferred call.

## Decision

Keep the snapshot made by `VPValMethod`. Ordinary and deferred calls share
the same receiver selection rules. On each call through an in-memory
concrete method value, copy its saved receiver with `TypedValue.Copy`
after `PushFrameCall` so realm borrowing still sees the original receiver's
package ID. Pass the copy to the method body. Pointer receivers continue
to share the pointee.

A direct value method selector creates a fresh snapshot for that call.
A selector that reads a function field can return a reusable method value,
so only the value method paths qualify for this shortcut. Lazy interface
dispatch already forms the receiver at call time. Keep the existing
pre-frame copy for stored bindings, whose receivers can contain references
to unread children.

For a value method selected through a pointer, use `PointerValue.Deref`
to read the value before binding. Use the pointer's declared element type
for method lookup, including when the pointer was converted to `*B`.

Popping a defer removes its arguments from the frame's GC roots. Clear
the vacated record and anchor the argument slice until the deferred call
has bound its parameters. A receiver copy can leave too little space for
the next call block, so keeping the arguments live only during the copy
would let that collection miss them.

## Alternatives considered

- Waiting until invocation to take the initial snapshot would let a change
  to `c` after binding alter what `f` sees.
- Copying every receiver again would also charge direct calls and lazy
  interface calls for a second snapshot.

## Consequences

The example now prints `bound 11 11 10`. Its direct and interface results
stay the same. Both calls to the byte method now see 10 even after the
slice element changes to 20.

The extra copy consumes gas and allocation budget. Larger structs
and arrays cost more to copy, and programs that depended on a previous
call's writes can take a different path.

With a fresh filetest store per run, bind `f := c.Next` once on
`Counter{N: 10}`, then call `f()` or `defer f()` in a loop. Each invocation
increments the field and returns it. The loop discards the result, so
the changed values do not affect the work. Identical sources on
`f99676966e` and with this fix gave these total gas readings.

| Calls | Ordinary before | Ordinary after | Deferred before | Deferred after |
| ---: | ---: | ---: | ---: | ---: |
| 0 | 6542 | 6542 | 6545 | 6545 |
| 1 | 8686 | 8825 | 8655 | 8794 |
| 2 | 10567 | 10845 | 10550 | 10828 |
| 10 | 25615 | 27005 | 25710 | 27100 |
| 100 | 194905 | 208805 | 196260 | 210160 |

Each additional copy of this struct costs 139 gas. Copying one field
costs 40, allocating its 40-byte slot costs 29 and allocating the
208-byte struct costs 70. At all five loop sizes gas stayed unchanged
for direct calls on a value or pointer, an interface method value,
a pointer-receiver method value and a value method reloaded from state.

If GC runs during deferred call setup, it now counts the argument slots
and visits their contents. This can increase the live byte count and GC
gas for any such defer, including the scan cost of 4 gas per anchored
slot. The measurements above did not force a collection.

These changes to results and gas require a coordinated chain upgrade.
Maintainers decide when to schedule it.
