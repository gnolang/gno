# Make `tryEvalStatic`'s error result meaningful

> **Status.** The code fix described here reached `master` in #6638, which also
> made `tryEvalStatic` refuse any expression whose evaluation could run code or
> read changeable state (`pr6638_cur_call_static_check_no_eval.md`). #5977 now
> adds this record and the missing tests. "Before the fix" below means the code
> before #6638.

## Context

`tryEvalStatic` (`gnovm/pkg/gnolang/preprocess.go`) evaluates an expression on a throwaway machine and reports whether it could be resolved statically. Its doc comment says "May fail for a variety of reasons", and it returns `(tv TypedValue, err error)`.

It has exactly one caller: the preprocess-time same-realm check for `f(cur, ...)` call sites (a non-crossing call of a crossing function), which rejects a cur-call into a different realm at compile time.

**Before the fix, two bugs in this pair cancelled each other out.**

### Bug 1 — `err` is always non-nil

The deferred recover has no `if r == nil` guard:

```go
defer func() {
    r := recover()
    if e, ok := r.(error); ok {
        err = e
    } else {
        err = fmt.Errorf("recovered panic with: %v", r)
    }
}()
tv = m.EvalStatic(last, x)
```

When evaluation succeeds there is no panic, so `recover()` returns `nil`. `nil` does not type-assert to `error`, so the `else` branch runs and sets `err` to `recovered panic with: <nil>`. The function therefore reports failure on success. `err == nil` is reachable *only* through the `*ConstExpr` early return.

### Bug 2 — the caller's branch is inverted

```go
ftv, err := tryEvalStatic(store, ctxpn, last, n.Func)
if err == nil {
    // This is fine; e.g. somefunc()(cur,...)
} else if ftv.IsUndefined() {
    ...
```

`somefunc()(cur,...)` is a callee that *cannot* be resolved statically — that is the `err != nil` case. The comment describes the opposite branch from the one it sits on. Read literally, this says "if we resolved the callee, skip the check", which would disable the check entirely.

### Why nothing failed

Bug 1 makes `err` unconditionally non-nil, so the `err == nil` branch is never taken and bug 2 never fires. Control always reaches the `else if` chain, where the real work keys off the *shape* of `tv` (`IsUndefined()`, `GetUnboundFunc() != nil`) rather than `err`. The check is correct — by accident.

Measured on the full `TestFiles` suite: the `err == nil` branch fires **0 times**. It is dead code.

The failure mode is quiet and asymmetric, which is what makes this worth fixing rather than leaving alone:

| Change | `zrealm_crossrealm17b.gno` | `interrealm_v2.txtar` |
|---|---|---|
| before the fix (both bugs) | passes | passes |
| fix bug 1 only | **fails** | **fails** — broken package deploys |
| fix bug 2 only | **fails** | **fails** |
| fix both | passes | passes |

Anyone who fixes the obviously-wrong `recover()` in isolation silently disables the compile-time cross-realm check. `interrealm_v2.txtar:188` records that this check is a *deploy-time gate*, not merely a nicer error location:

```
## a foreign realm is rejected at PREPROCESS time. Demonstrated as
## a fail-to-deploy package below.
! gnokey maketx addpkg -pkgdir $WORK/fail_nocross ...
stderr 'cannot cur-call to external realm function'
```

With bug 1 fixed alone, that txtar reports `unexpected "gnokey" command success` — the intentionally-broken package **deploys**. A realm containing an illegal cross-realm cur-call would reach the chain and fail at call time rather than being rejected at `addpkg`.

The existing tests do catch this. What they do not do is explain *why* the two lines must move together — and bug 1 looks self-evidently safe to fix on its own. That gap is what this ADR exists to close.

## Decision

Fix both, together.

```go
defer func() {
    r := recover()
    if r == nil {
        return // no panic: evaluation succeeded, leave err nil
    }
    ...
}()
```

```go
if err != nil {
    // Couldn't resolve statically.
    // Defer to the runtime check.
} else if ftv.IsUndefined() {
```

`err` now means what its signature says, and the caller's branch matches its comment.

## Consequences

- **No behaviour change in any exercised case.** The `else if` chain already discriminated on `tv`'s shape, and it reaches the same verdict for every input the suite produces. Full `TestFiles` passes.
- One latent hole closes. A `*ConstExpr` callee (`err == nil` via the early return) previously **skipped** the realm check; afterwards it goes through the `else if` chain like any other resolved callee. The existing suite never produces one (0 hits), but it is constructible: a typed-nil conversion, `type F func(cur realm); F(nil)(cur)`, preprocesses to a `*ConstExpr` callee. Its `GetUnboundFunc()` is nil, so the chain is a no-op and the call fails at runtime with `call of nil function` both before and after the fix. A `*ConstExpr` holding a concrete func from another realm is now rejected; no source shape producing one was found, so `TestCurCallCheck_ConstExprCallee` (new) builds one in the AST. `zrealm_crossrealm_curcall_constnil.gno` (new) covers the typed-nil case.
- The runtime check in `machine.go` (the `IsCrossing` path in `PushFrameCall`) remains the authoritative enforcement point. The preprocess check stays best-effort.
- Regression guards. Between them they catch either bug reintroduced alone:
  - `TestTryEvalStatic_ErrNilOnSuccess` (`preprocess_tryevalstatic_test.go`) pins the success half of the contract directly: without the `r == nil` guard it fails with `recovered panic with: <nil>`. It guards bug 1 only: it calls `tryEvalStatic` directly, so re-inverting the caller's branch (bug 2) leaves it passing.
  - `TestTryEvalStatic_ErrSetOnEvalFailure` (new, same file) pins the failure half: an interface method, preprocessed, whose evaluation panics must report that panic as `err`. It fails if the recover drops evaluation panics. `TestTryEvalStatic_ErrSetOnFailure` does not cover this: its expression is not preprocessed, so it fails before any evaluation.
  - `TestCurCallCheck_ConstExprCallee` (new, same file) pins the caller: a `*ConstExpr` callee from another realm is rejected, one from the same realm is not. It fails if the caller skips `*ConstExpr` callees, and with either bug alone.
  - `zrealm_crossrealm17b.gno` (existing) asserts a *preprocess-time* rejection — its expected error carries a `file:line` prefix. If the check is skipped, `machine.go` emits the same message without a prefix and the test fails.
  - `interrealm_v2.txtar` (existing) asserts the offending package *fails to deploy*. If the check is skipped, `addpkg` succeeds.
- **No `.gno` filetest shows a behaviour difference.** Because the two bugs cancel, every Gno program tried behaves identically before and after the fix, including the typed-nil `*ConstExpr` case above. The defect is at the Go level, in `tryEvalStatic`'s contract, which is why its guards are Go unit tests rather than filetests.

## Alternatives considered

1. **Fix only the `recover()` guard.** The obvious local fix, and wrong: it disables the static check. Rejected — this is exactly the trap the ADR documents.

2. **Drop `err` from the signature and return only `tv`.** Honest about how the caller behaves today (it discriminates on `tv`'s shape). But it discards a genuine signal and forces every future caller to re-derive "did this resolve?" from value shape. Rejected — fixes the symptom, keeps the confusion.

3. **Leave it alone; it works.** It worked only while both bugs were present. The next person to fix one in isolation ships a silently weakened compile-time check. Rejected.

4. **Add a filetest pinning the `ConstExpr` path as a regression guard.** The path is reachable (`F(nil)(cur)`), but only with a nil func, which the chain ignores, so the verdict is the same either way and such a filetest cannot fail on a regression. Added anyway as coverage (`zrealm_crossrealm_curcall_constnil.gno`), not as a guard; `TestCurCallCheck_ConstExprCallee` is the guard.

5. **Rely only on the existing tests as guards.** They do catch a single-bug regression — that is the evidence for the table above — but they diagnose it badly. `zrealm_crossrealm17b`'s subject is embedded-container method dispatch, and it fails with an "error moved to runtime" diff; the txtar fails with `unexpected "gnokey" command success`. Neither names `tryEvalStatic`, and someone fixing the "obviously wrong" `recover()` would have to work backwards from either to find out why. The unit tests fail on the contract that broke. Kept both kinds.

## Scope notes

Found while merging master into #5689 and reviewing the surrounding cur-call check. Independent of that PR, which contributes only regression tests. The `recover()` block dates to #4316 (xform2).
