# ADR: a crossing call stores a copy of its caller's realm value

## Context

`rlm.IsCurrent()` and `cross(rlm)` accept a realm value when it is the
topmost crossing frame's `cur`, compared by heap-item identity.
`cur.Previous()` returned the `prev` field verbatim, which is the caller's
own `cur`. A realm the caller crossed into could keep that value in a
closure or an error value. Once the call returned and the caller ran that
code, the caller's frame was topmost again, so the kept value passed
`IsCurrent()` and `cross`, and any gate trusting them accepted the callee
as the caller.

Three shapes reach it: a `maketx run` calling a closure a realm returned,
a realm formatting an error a realm it called returned, and a sub-realm
token whose parent is the caller's `cur`.

## Decision

When a crossing call mints the callee's `cur`, `installCrossingCur` stores
a copy of the caller's realm value as its `prev`: the same fields under a
fresh heap item, with a sub-token's parent cleared. No frame's `cur` is
that heap item and the copy has no parent to match through, so it is never
current. `Previous()` returns the stored copy, and `Sub()` hands the same
`prev` to its token, so no `prev` field holds a live `cur`; only the test
stdlib's `testing.MakeRealm` stores a `prev` a test passes it as given.

An origin-shaped caller value is copied too: on chain no frame's `cur` has
that shape, while `testing.SetRealm` gives one to a test's frame. The fresh
per-tx origin a MsgCall root starts from is held by no frame and is stored
as is.

## Alternatives

- Copying on every `Previous()` read leaves the caller's live `cur` in each
  callee's `prev` field, and `Sub()` copies that field into its token, so
  every reader of `prev` has to remember the copy. Two reads of
  `cur.Previous()` would also compare unequal, and each read would pay for
  a copy, though most call sites read one accessor and drop the value.
- Asking which code holds the value, as the ephemeral-realm rule does,
  would also refuse a realm passing its own `cur` to another realm's
  non-crossing function, which the interrealm model allows.

## Consequences

- `cur.Previous()` returns the same value on every read, so
  `cur.Previous() == cur.Previous()` and `sub.Previous() == cur.Previous()`
  hold, but it never equals the caller's own `cur`. `Address()`,
  `PkgPath()`, the classification methods and `Previous()` on it answer as
  before.
- A realm value read through `Previous()` cannot be presented to
  `IsCurrent()`-gated APIs or to `cross`. It passed them only while the
  caller's own frame was topmost, which is the replay above.
- Every realm value mint charges the allocator what `GCVisitorFn` counts
  for the value: its pointer, heap item, struct, fields and each field's
  own value. The mint charged the heap item alone before. A crossing call
  made from a realm or a `maketx run` also pays for the copy, while
  `Previous()` allocates nothing.

## Tests

`gno.land/pkg/integration/testdata/realm_previous_detached.txtar` keeps
`cur.Previous()` in each of the three shapes and checks that it reads not
current, and `realm_previous_govdao_executor.txtar` beside it keeps it in
the error a govDAO proposal's own `Executor` returns, which govDAO formats
once `Execute` is done.
`gnovm/tests/files/zrealm_previous_user_override.gno` does the same under a
`testing.SetRealm` user realm,
`gnovm/tests/files/zrealm_previous_kept_shapes.gno` in a method value, a
defer, a raw return, two hops, the `Previous()` of a sub-token the callee
mints, and a kept sub-token's `Sub` and `cross`, and
`gnovm/tests/files/zrealm_cur_method.gno` records the identity change and
that two reads agree. `TestRealmValueMintCharged` pins the charge.
