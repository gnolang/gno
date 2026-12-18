# ADR: Preprocess range, switch, and expression rewrites with `preprocess1`

## Context

In `gnovm/pkg/gnolang/preprocess.go`, `Preprocess` runs `initStaticBlocks`, `preprocess1`, `codaInitOrderDeps` (on `*FileNode`), and the post-preprocess coda passes (`codaHeapDefinesByUse`, `codaHeapUsesDemoteDefines`, `codaPackageSelectors`) over every outermost `BlockNode` in `n`.

Seven expression-preprocessing sites inside `preprocess1` (and its helper `doConvertType`) called `Preprocess` recursively:

- `*RangeStmt` (`TRANS_BLOCK`, `n.X`)
- `*SwitchStmt` (`TRANS_BLOCK2`, `n.X`)
- `*SwitchClauseStmt` (`TRANS_BLOCK`, type-switch and value-switch `n.Cases[i]`)
- `*BinaryExpr` (`TRANS_LEAVE`, non-`uint` shift RHS rewrite `n2`)
- `*SelectorExpr` (`TRANS_LEAVE`, promoted embedded-field rewrite `nx2`)
- `doConvertType` (implicit named-type conversion rewrite `cx`, reached e.g. from `checkOrConvertType` on a value-switch case)

When any of those expressions contained a function literal referencing a variable outside an enclosing closure, the recursive `Preprocess` ran `codaHeapDefinesByUse` with a truncated block stack starting at `last` (omitting enclosing `*FuncLitExpr` frames). It attached the capture only to the inner closure and rewrote the inner `NameExpr` to `NameExprTypeHeapUse`. The outer `codaHeapDefinesByUse` then skipped it (`n.Type != NameExprTypeNormal`), leaving enclosing closures without the capture and panicking in `(*Machine).doOpFuncLit` (#6464).

The premature nested `Preprocess` calls caused three additional bugs on the same paths:

1. In package-level `var` initializers containing a closure inside `for range` or `switch`, nested `codaPackageSelectors` rewrote references to other package-level declarations into `*SelectorExpr` before `codaInitOrderDeps` ran on `*FileNode`, hiding init-order dependencies.
2. In a package-level `var` initializer containing a shift with a closure RHS (`var a = 1 << func() int { return lateInt }()`), nested `Preprocess`'s deferred cleanup cleared `ATTR_PREPROCESS_INCOMPLETE` early on `n2`, causing `Machine.EvalStaticTypeOf` to panic with `expression not yet preprocessed`.
3. For a closure in any of these paths reading its own non-captured local name, `codaHeapDefinesByUse` ran twice (recursive coda plus outer file coda), double-charging `OpCPUSlopePreprocessClosureScan`.

## Decision

1. **Switch those seven recursive `Preprocess` calls to `preprocess1`**, matching the precedent set for `append` and `copy` in #6504 (`pr6504_preprocess_closure_scan_gas.md`).
   - `*RangeStmt`, `*SwitchStmt`, and `*SwitchClauseStmt` operands are existing AST children already visited by `initStaticBlocks`.
   - `*BinaryExpr` (shift), `*SelectorExpr` (embedded field), and `doConvertType` wrap already-initialized operands in expression nodes introducing no `BlockNode` or declaration. Preserving `ATTR_PREPROCESS_SKIPPED` / `ATTR_PREPROCESS_INCOMPLETE` until the outer `Preprocess` exits also fixes deferred package-level shift preprocessing.
   - All coda passes now run once from the outermost `Preprocess` call with the complete lexical block stack.

2. **Fail fast on closure capture-count mismatch in `doOpCall` and `doOpReturnCallDefers` (`gnovm/pkg/gnolang/op_call.go`).**
   Before copying `fv.Captures` into the block tail, verify `len(fv.Captures) == len(fle.HeapCaptures)` whenever `fs` is a `*FuncLitExpr`. Previously, `b.Values[len(b.Values)-len(fv.Captures)+i]` right-aligned a shorter pre-upgrade vector (e.g. `[y]`) into a rebuilt `[y, x]` layout, silently binding `y` into `x`'s slot and leaving `~y` uninitialized. The length check fails fast with `closure capture count mismatch: have %d, want %d` at zero gas cost on valid calls.

## Alternatives considered

- **Also replace `Preprocess` in `predefineRecursively2` (`*ValueDecl`, `*TypeDecl`, `*ImportDecl`).** Rejected because a local `var g = func() { y() }` directly inside a closure runs with `last == *FuncLitExpr`. On master, a common working closure like `func() { if false { x() }; var g = func() { y() }; _ = g; y() }` already succeeds and persists `[y, x]`; deferring `predefineRecursively2` flips it to `[x, y]`, silently swapping slots on persisted closures after restart.
- **Guard coda on the global `preprocessing` atomic counter.** Rejected because `preprocessing` is shared across concurrent goroutines.
- **Left-align shorter capture vectors in `op_call.go`.** Rejected because `FuncValue.Captures` is persisted positionally without names (`realm.go`, `gnolang.proto`); left-alignment still silently misbinds `[y]` -> `[x, y]`.

## Consequences

- **Consensus and replay:** Consensus-breaking; validators must activate this change together at a coordinated upgrade height rather than replaying prior blocks from genesis.
  - Closures in `for range`, `switch` tag, type-`switch` tag, `switch` `case`, promoted embedded-field selectors, implicit named conversions, and shifts inside enclosing closures now succeed as in Go instead of panicking in `doOpFuncLit`.
  - Package-level `var` initializers referencing later package variables from those paths now record init-order dependencies and preprocess cleanly.
  - Preprocess CPU gas changes on previously successful programs using a closure in any of the six value-expression paths: non-captured local reads are scanned once instead of twice (saving 5 gas/frame), while outer captures pay the full enclosing closure-stack scan and capture charges (`TestPreprocessClosureScanGas/range_and_switch_single_scan_and_full_capture`).
  - Runtime gas also increases for any closure whose capture vector grows: each added capture incurs the existing per-capture charges at closure creation (`OpCPUSlopeFuncLit`) and on every direct or deferred call (`OpCPUSlopeCallCapture`), and may add block-allocation gas depending on block capacity and pool reuse, even on invocations that skip the branch referencing the added capture.

- **Persisted closures across node restart (`PreprocessAllFilesAndSaveBlockNodes`):**
  - **Capture-count growth (`[y]` -> `[y, x]`):** A closure persisted before upgrade can have a working branch (`if !mode { return y }`) and a later reachable (or unreachable) branch with a `for range`, `switch`, selector, conversion, or shift closure referencing `x`. Master persisted `[y]` (`len = 1`), while restart rebuilds `[y, x]` (`len = 2`). Calling such a pre-upgrade closure now panics on entry (`closure capture count mismatch: have 1, want 2`, `TestClosureCaptureCountMismatch`) rather than silently binding `y` into `x`'s slot; even its previously working branch fails. Because the persisted `[y]` vector contains no reference to the missing `x` heap cell, a simple vector permutation cannot migrate it.
  - **Same-count capture reordering (`[y, x]` -> `[x, y]`):** Affects **all six value-expression** sites (`*RangeStmt`, `*SwitchStmt`, value-switch `*SwitchClauseStmt`, `*BinaryExpr` shift, `*SelectorExpr` embedded field, `doConvertType`; the type-switch case-type site replaces its operand with a `*constTypeExpr` leaf before the outer capture walk):
    - When a conditional branch first references `x` inside a `for range` operand, `switch` tag, or `switch` case closure and the outer closure later reads `y` then `x` directly (`func(flag bool) int { if flag { for range func() []int { _ = x; return nil }() {} }; return y*10 + x }`), master hid the earlier `x` inside nested `Preprocess` and persisted `[y, x]` (working when `flag == false`), while restart discovers `x` first and rebuilds `[x, y]`.
    - Similarly, direct `*BinaryExpr` shift, `*SelectorExpr` embedded field, or `doConvertType` rewrites inside a closure (`last == *FuncLitExpr`) after an earlier `x` use recorded `[y, x]` on master and rebuild `[x, y]`.
    - Because old and new vectors have equal length, the call guards pass on both direct and deferred calls and silently swap `x` and `y` even when skipping the affected branch (`TestClosureSameCountCaptureOrderUpgradeBoundary`).
  - **Pre-activation audit / migration requirement:** An AST scan of all 1,775 `.gno` files in `examples/` and `gnovm/stdlibs/` found zero non-test matches for `RangeStmt`, `SwitchStmt`, `TypeSwitchStmt`, `CaseClause`, `SelectorExpr`, or shift `BinaryExpr` containing a `FuncLit` (only 2 quarantined `_test.gno` `RangeStmt` matches and 257 test-file `SelectorExpr` matches). Before activating this upgrade on a live chain, operators **must** diff old vs. new `FuncLitExpr.HeapCaptures` name layouts across all deployed packages/realms:
    - For equal-length reordered closures, permute affected persisted `FuncValue.Captures` vectors to the new name order prior to activation.
    - For capture-count-growth closures, recover the missing heap cell with its original identity or recreate the closure; **block activation** if any live persisted closure exhibits capture-count growth and neither recovery nor recreation is possible.
