# ADR: the static cur-call check evaluates no code and no changeable state

## Context

A non-crossing call of a crossing function, `f(cur, ...)`, may only call a
function of the caller's own realm. Preprocess checks this early
(`preprocess.go`, the `case Name("cur")` branch of the call-expression leave):
it resolves the callee with `tryEvalStatic`, which runs `Machine.EvalStatic`,
and rejects the package if the callee belongs to another realm. The
authoritative check is at run time, in `PushFrameCall` (`machine.go`), which
panics when a non-cross call reaches a crossing function whose realm is not
`m.Realm`.

Evaluating an expression runs any code it contains and reads the current
state of any package it selects from, and preprocessing does not only run at
deploy: `VMKeeper.Initialize` re-preprocesses every stored package when a node
boots (`PreprocessAllFilesAndSaveBlockNodes`). The check must therefore
neither run code nor depend on state that can change after deploy, and it
evaluated callees for which that does not hold.

Separately, `tryEvalStatic` set `err` even on success (its `recover` had no
`r == nil` guard), and its caller's branch was inverted in the matching
direction, so the two cancelled out. That is the subject of gnolang/gno#5977,
whose change and unit tests are folded in here.

## Decision

1. `tryEvalStatic` refuses, with `errStaticEvalUnsafe`, to evaluate an
   expression that is not `isStaticEvalSafe`, i.e. one whose evaluation could
   run code or read something that can change after deploy. Safe are:
   - a `ConstExpr` or a `NameExpr`;
   - a chain of `SelectorExpr`s on a name that is not an import, possibly
     through the `RefExpr` the preprocessor inserts for a pointer-receiver
     method. `tryEvalStatic` reads such a name from static blocks and a
     throwaway package, never from the stored package;
   - `pkg.F`, with `pkg` an import and `F` a function `pkg` declares
     (`NameSource` type `NSFuncDecl`). A function declaration cannot be
     assigned to (`assertValidAssignLhs`). Evaluating it can only reject the
     call, since `F` never belongs to the package being preprocessed; it is
     still evaluated so that such a deploy uses the same gas as before.

   `isStaticEvalSafe` decides from the preprocessed expression and
   declarations alone: a name is an import if it carries either mark
   preprocessing leaves on one (the `*PackageType` it caches, or
   `ATTR_PACKAGE_PATH`), and `F` is a function declaration per its package
   node's `NameSources`. A selector on an import is safe only as the whole
   expression, and only with `ATTR_PACKAGE_PATH` present. Every other
   expression is refused. The cur-call check is `tryEvalStatic`'s only caller,
   and leaves a refused callee to the runtime check.
2. Fix `tryEvalStatic`'s error result and its caller's branch together
   (gnolang/gno#5977): `err` is nil exactly when the callee resolved.

Both callees the existing tests reject at deploy are `pkg.F` with `F` a
function declaration (`owned.PublicSet` in `interrealm_v2.txtar`,
`crossrealm.CallFooerFooCur` in `zrealm_crossrealm17b.gno`), so they still fail
to deploy. Every callee the check still evaluates is evaluated exactly as
before, so its gas and verdict do not change. `TestCurCallCheckGas` pins, with
the values master gives, the deploy gas and verdict of 15 packages whose only
difference is such a callee. Between them they start from each kind of name a
still-evaluated callee can start from: a package-level function, a
package-level variable, a parameter, a local variable, a captured variable,
and an import (`pkg.F`). They also select methods and func fields on this
package's variables, on locals and on parameters, directly, through a pointer
and through embedding, including methods of another realm's type. A
`ConstExpr` callee is not among them: no Gno source produces one at this site
(gnolang/gno#5977).

## Safeguard checklist

This narrows a check, so per AGENTS.md, everything that relied on the static
evaluation:

| relies on it | before | after |
|---|---|---|
| cur-call to another realm rejected at all | runtime check in `PushFrameCall`, reached by `doOpPrecall` (function values, bound methods, lazy interface binds) and `doOpReturnCallDefers` (deferred calls) | unchanged; filetests cover a refused callee on each of these call paths |
| cur-call to another realm rejected at deploy | any callee whose evaluation succeeded | `pkg.F`, and selector chains on this package's names; through a refused callee, it now deploys and fails when called |
| same-realm cur-call | allowed | allowed (`zrealm_curcall_static_eval_local.gno`) |
| deploy gas | charged every callee's evaluation | unchanged for the callees still evaluated (`TestCurCallCheckGas`); nothing charged for the others |
| node boot (`VMKeeper.Initialize`) | evaluated every callee against the node's current state | evaluates only callees that run no code and read no changeable state, so it gives the deploy-time verdict |
| replay of past blocks | n/a | a deploy whose cur-call callee is no longer evaluated replays with different gas, and without the evaluation's effects |
| other `EvalStatic` callers (`evalStaticType`, `evalStaticTypeOf`, `evalConst`, the native generic lookup in `types.go`) | unchanged | unchanged; their operands are types or constants, which the type checker enforces |

## Alternatives considered

1. **Evaluate names and selector chains of any kind** (this change's first
   version, and close to the proposal in the report). Runs no code, but still
   reads state that can change after deploy; the boot-state test fails on it.
2. **Never evaluate; check declarations only.** Equally safe, and less code
   than evaluating some callees. But the evaluation costs gas at deploy (a
   package with ten `a(cur)` calls to a local `a` cost 2,746,168 gas to deploy
   with it and 2,745,058 without, the same package and transaction otherwise),
   so dropping it for every callee changes deploy gas for nearly every realm
   with a cur-call, where this change touches only the callees it must; and a
   method on a variable of this package whose type comes from another realm
   would no longer be caught at deploy.
3. **Isolate the evaluation** (a deep copy, or a separate object cache). Still
   runs package code at boot, outside any transaction and gas meter, and still
   reads state that can change. Rejected.
4. **Meter boot-time preprocessing, or recover there.** Changes how a problem
   at boot shows, not whether code runs or changeable state is read. Rejected.
5. **Drop the static check; rely on the runtime check alone.** Also safe. But
   `interrealm_v2.txtar` records the deploy-time rejection of `other.F(cur)` as
   intended behaviour, and keeping it costs nothing. Rejected.
6. **Fix only the `recover` guard, or only the branch.** Either one alone
   disables the static check; see gnolang/gno#5977's ADR. Both together.

## Consequences

- **Hardfork.** Deploy gas and effects change for a package whose cur-call
  callee is no longer evaluated, so replaying such a deploy under the new
  binary gives a different result. The fix must activate at a coordinated
  height.
- **Some broken packages now deploy.** A cur-call to another realm through a
  refused callee fails at call time instead of at `addpkg`. Every such call is
  still rejected.
- **Before activation, list the deployed packages whose cur-call callee is no
  longer evaluated.** In `examples/`, the only ones are three call sites in test
  code (`r/gnoland/ghverify/contract_test.gno` and the test realm
  `r/tests/vm/crossrealm`). None was rejected at preprocess before, and the
  suites that exercise them pass unchanged.
- **If gnolang/gno#5977 merges first**, drop its hunks and
  `preprocess_tryevalstatic_test.go`, which is identical to its, from this
  change.

## Tests

- `gno.land/pkg/integration/testdata/cur_call_static_check_side_effects.txtar`:
  neither deploy nor boot runs the callee's code (`Touch` returns 1, 2, 3).
  Fails without the fix.
- `gno.land/pkg/integration/testdata/cur_call_static_check_boot_state.txtar`:
  after the variables a stored package cur-calls through change, the node
  boots, and the runtime check rejects each call: one variable of an imported
  package (fails without the fix), and five of the package's own (pass without
  it too, pinning that those are read from static blocks).
- `gnovm/tests/files/zrealm_curcall_static_eval_side_effect.gno`: preprocessing
  does not run the callee's code (prints 0). Fails without the fix.
- `gnovm/tests/files/zrealm_curcall_static_eval_refexpr.gno`: the same through
  the `*RefExpr` case of `isStaticEvalSafe`, an `&T{...}` receiver. Fails
  without the fix.
- The other nine `gnovm/tests/files/zrealm_curcall_static_eval_*_external.gno`
  filetests: the runtime check rejects a cur-call to another realm through a
  refused callee, with no `file:line` prefix, i.e. from `machine.go`. Without
  the fix, all but the two interface-method ones are rejected at preprocess
  instead, by evaluating the callee. Two of them defer the call, through a
  bound method and through a lazy interface bind.
- `gnovm/tests/files/zrealm_curcall_static_eval_ownvar_method_external.gno`: a
  method on a variable of the caller's own package is still rejected at
  preprocess, as before.
- `gnovm/tests/files/zrealm_curcall_static_eval_local.gno`: the paths left to
  the runtime check still allow a callee of the caller's own realm.
- `examples/gno.land/r/tests/vm/staticeval`: the realm these filetests call.
- `gnovm/pkg/gnolang/preprocess_staticevalsafe_test.go`:
  `TestTryEvalStatic_RefusesUnsafe` pins that `tryEvalStatic` refuses an unsafe
  expression without evaluating it; `TestIsStaticEvalSafe_FailsClosed` that a selector on
  a package name carrying only one of its two marks is refused.
- `gno.land/pkg/sdk/vm/cur_call_gas_test.go`: `TestCurCallCheckGas` pins the
  deploy gas and verdict, equal to master's, of 15 packages covering each kind
  of name a still-evaluated callee can start from (see the Decision).
- `gnovm/pkg/gnolang/preprocess_tryevalstatic_test.go` (from #5977, unchanged):
  `TestTryEvalStatic_ErrNilOnSuccess` and `TestTryEvalStatic_ErrSetOnFailure`
  pin the error contract.
