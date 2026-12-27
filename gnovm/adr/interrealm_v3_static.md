# ADR: Interrealm v3 — Static Type-Safe Interrealm Specification (Post PR #6495)

* **Status:** Draft Proposal
* **Supersedes / Builds On:** PR #6495 (cross to write — four interrealm rules), PR #6207 (`mutable(x)` read-only by default)
* **Scope:** Gno language syntax, static type checker (`gnovm/pkg/gnolang`), transpiler (`gnovm/pkg/transpiler`), minimal VM runtime hooks

---

## 1. Context & Problem Statement

PR #6495 established four interrealm security rules — **R1 Cross to write**, **R2 Code that arrives as a value**, **R3 Types stay home**, and **R4 The ticket stays in its call** — enforcing most of them dynamically at runtime (`callstart.go`, `lend.go`, `machine.go`, and birth/copy checks) with selective preprocess checks and lint warnings.

While PR #6495 closes the major interrealm authority loopholes, enforcing interrealm safety primarily at runtime leaves four structural costs:

1. **Late failure:** Violations that are decidable from declared types, signatures, and a single function's body fail at execution time instead of deploy/check time.
2. **Syntactic heuristics & known limits:** Inferring R2 callback loans without type-level annotations produces five documented ergonomic limits (reassigned locals/package vars lend nothing, `lib.Default.Each(func...)` is refused, local helpers inside lent literals are refused, method values never write, and another realm's plain function gets no loan).
3. **Runtime overhead & complexity:** Maintaining runtime loan lists (`lend.go`), walking slice arguments for live loans (`sliceMayHoldFunc`), checking direct-import trust on interface dispatch (`machine.go`), and checking R3 struct/array copies at runtime add VM complexity and per-call cost.
4. **Unchecked cross-realm reference hazards:** As documented in PR #6207 (§5.1d), a caller can hand a realm a reference to one of the realm's own stored objects, causing a confused-deputy write if the realm mutates an incoming argument.

---

## 2. Design Goals & Soundness Bar

Gno shall meet a **high static-safety standard** for interrealm isolation, catching every violation decidable from local types and signatures at deploy time:

1. **Soundness (Hard Requirement):** Every statically-decidable interrealm write, escape, or boundary violation is refused at deploy/check time.
2. **Local, Modular, $O(N)$ Checking:** Every function is checked using only its own body, language keywords, and the declared types/signatures of what it references (separate compilation, linear time, deterministic across all validators).
3. **Explicit & Minimal Runtime Boundary:** Only checks that genuinely depend on a runtime value or cross a `0.9`/`0.10` version boundary remain at runtime:
   * Explicit mutable downcasts `v.(mut T)` (Bucket B, §3.4 — checks concrete type/marks + `owner(v) ∈ {R_act, Fresh}`).
   * Dynamic callee checks when lending a `scoped func` through a function variable (`assertLentParams`, §5 — refuses another realm's function or `0.9` code).
   * Mixed-version / type-erased guards: `plainIfaceMutCall` for `0.9` plain interfaces and `0.9` callers, `mutErasedCall` for `mut func` invoked without `mut`, `foreignLib` (`directImports`) view-only guard on unimported library objects, and runtime `checkCopy` for copies only a runtime value decides (e.g., a method value through an interface).
4. **Security First, Then Ergonomics:** Eliminate PR #6495's five syntactic known limits and PR #6207's confused-deputy argument hazard without introducing a Rust-style borrow checker or lifetime parameters.

---

## 3. Core Design: 3 Static Primitives + 1 Explicit Runtime Primitive

### 3.1 Primitive 1 — Transitive Mutability (`mut` vs. Default Read-Only)

* Reference types (`*T`, `[]T`, `map[K]V`), interfaces (`I`), and `any` are **read-only by default**.
* `mut *T`, `mut []T`, `mut map[K]V`, `mut I`, and `mut any` grant write access.
* `mut` on any other type, such as `mut int` or `mut T` for a struct `T`, is a compile error, not a no-op.
* **Coercion:** `mut *T` implicitly coerces to `*T` (and similarly for slices, maps, interfaces, and `mut any -> any`).
* **Deep (Transitive) Read-Only Projection (`ro(τ)`):** Reading any field, slice element, or map entry through a read-only reference strips `mut` recursively. Copying a read-only struct cannot produce a mutable slice or map (closing the shallow-copy aliasing hazard).
* **Per-Method `mut` Interfaces:** Every `0.10` interface method is **read-only by default** unless marked `mut` (`mut Write(p []byte) (int, error)`, `mut Swap(i, j int)`) or declared crossing (`cur realm`; crossing methods cannot also be marked `mut`).
  * **Calling:** A read-only interface method is callable on both plain `I` and `mut I`. A `mut M(...)` method — or any non-crossing method taking `realm`, a non-lent `scoped` parameter (D5), or a func taking `mut` — is callable **only through `mut I`**; calling or binding it on plain `I` (or a read-only view of `mut I`) is refused at **deploy time**. A read-only interface method may take `mut` data (`PutUint16(b mut []byte, v uint16)`) and is called through plain `I` with the caller's own writable data (D7).
  * **Satisfaction (deploy time and runtime assertions/switches):**
    * A `0.10` read-only interface method (`IfaceMethodRead`, including builtin `error.Error`) **refuses** any `0.10` concrete method whose receiver carries write (`mut` receiver, value receiver with `mut` fields per D3, or promoted from an embedded `mut`/unknown interface) — on both plain `I` and `mut I`. Interface-to-interface satisfaction also refuses a `mut` or `0.9` (unknown) interface method where a `0.10` read-only method is required.
    * A `0.10` `mut M(...)` interface method (`IfaceMethodMut`) is **covariant** in receiver mutability: both read-only receivers (e.g., `io.Discard`) and `mut` receivers satisfy it. When forming `mut I`, any concrete `mut` receiver (or `0.9` receiver) must be reached through a writable path (non-`mut` embedded pointers/interfaces are refused at deploy time and runtime). When forming plain `I` (e.g., `sort.IsSorted(sort.IntSlice(roSlice))`), `mut M(...)` is uncallable on plain `I`, so only the read-only methods and all parameter/result qualifiers are checked.
    * `0.9` interfaces carry `IfaceMethodUnknown`: they continue to satisfy/accept `0.10` mut-receiver types and are guarded at runtime by `plainIfaceMutCall` (D1).
  * **Narrowing & Identity:** `mut I` narrows to any plain interface it satisfies, never back; `mut` on an embedded interface inside `interface { ... }` is refused (mark `mut` on the methods or on the interface holder). Per-method `MutRecv` marks are saved with stored types (`FieldType.MutRecv`, outside `TypeID`), and `v3SameMarks` requires identical `MutRecv` across writable aliases (`mut *I1` vs `mut *I2`). This eliminates Rule (a)'s silent deploy-pass/runtime-panic trap for all `0.10` interfaces while keeping the runtime guard for `0.9` interop.

### 3.2 Primitive 2 — Scoped / Non-Escaping Types (`scoped`)

* A `scoped` value **cannot escape** its lexical call frame: it is rejected in `return`, `defer`, `panic`, `&x`, composite literals (structs, slices, maps, arrays), assignment to outer variables or globals, and conversion to `any`.
* Unifies **R4** (`realm` is inherently `scoped`, immutable, and non-addressable) and **R2** (`scoped func(...)` for lent callbacks and bound mutating method values).
* Eliminates `lend.go`, runtime loan lists, and runtime slice walks completely.

### 3.3 Primitive 3 — Realm-Pinned Value Types (R3)

* Any `struct` or `[N]T` defined in a realm `/r/R` is **non-constructible and non-copyable** outside `/r/R`.
* Outside `/r/R`, any type declaration (alias **or** defined type `type Evil R.Struct`), struct field, array/slice element type, composite literal, type conversion, or value param/return containing `R`'s struct or array **by value** is rejected at check time. External code may only hold `*R.T`.
* **One copy rule.** The type check (`realmvalue.go`, every `gno` version, genesis replay included) refuses each copy the source decides: a held value (a `v.(T)` result included), each key and element a range clause assigns to existing variables, and a method value or deferred call of a value-receiver method, which keeps a copy of its receiver. The run-time `checkCopy` stays as the backstop for copies only a running value decides (a method value taken through an interface). The `0.10` load-time check keeps R3's construction and declaration refusals and judges no copy. `&v` of another package's variable is a read-only pointer, as reading `v` is.
* An unnamed struct with an unexported field belongs to the realm declaring it, as the run time's `realmOwnsStruct` says; one with only exported fields belongs to no realm and copies freely. The `0.10` load-time check still refuses constructing the latter through another realm's alias (`R.S{N: 1}`), a follow-up.
* A crossing function writes no other package's variable, directly or through an index or field (`pkg.Arr[0] = 5`); preprocess also writes a package's own variables as `pkg.X` inside closures, so the check tells the two apart by package path.

### 3.4 Explicit Runtime Primitive (Bucket B — `v.(mut T)`)

* Plain interfaces (`any`, `io.Writer`, etc.) are read-only and **cannot** be asserted to a `mut` type (`x.(mut *T)` or `x.(mut I2)` on a plain interface is a compile error, closing PR #6207's confused-deputy argument hazard).
* Any **`mut` interface `mut I`** — including `mut any` (e.g., returned by `mutTree.GetMut(k) (mut any, bool)`) and non-empty `mut` interfaces (`mut io.Writer` -> `w.(mut io.StringWriter)`, `switch x := w.(type) { case mut io.StringWriter: }`) — permits `u, ok := v.(mut T)` and `case mut T:` in `RW(P)` or `Poly` mode.
* A type assertion or type switch compares marks as well as shape: `a.(func() mut *T)` matches only a func whose result is `mut *T`, in the creating transaction and in every later one (D4).
* At runtime, `v.(mut T)` performs an $O(1)$ check: (a) concrete type matches `T` (or implements `I2` without `ifaceMethodMutMismatch`), and (b) `owner(v) ∈ {R_act, Fresh}` (where `R_act` is the currently active writable realm; immutable primitive values, nil/empty-backed slices, and stdlib-owned zero-field structs such as `io.Discard` / `&os.stdoutWriter{}` also pass because they carry no writable realm state).
* Non-reference value types (primitives, non-projected named structs/arrays such as `discard{}` or `nopCloser{mut io.Reader}`, unnamed structs/arrays containing no non-`mut` reference fields) and plain non-`mut`, non-`roFromMut`, non-`scoped` `0.10`/unnamed function types (e.g., `writerFunc`, `http.HandlerFunc`) may satisfy `mut I` / `mut any`, provided interface methods pass `ifaceMethodMutMismatch` (including rejecting promoted `0.9` receivers across non-`mut` embedded pointers). Plain function types carry no mutable state and cannot widen to `mut func` (`v3AssertMarksOK`) or gain a `mut` receiver (`v3IfaceAssertRootMut`) through `mut any`. Read-only-projected named types (including `ROProject(mut MyF)`), `0.9` named func types, and unnamed structs/arrays containing non-`mut` reference fields remain refused (`cannotEnterMutIface`).

---

## 4. The Two Realm Boundary Laws

Because Gno is garbage-collected and permits aliasing within a single realm, Rust-style lifetimes and borrow checking are avoided completely by enforcing two boundary laws:

* **Law B1 (No `mut` Across Realms):** Exported functions/methods of a realm `/r/R` and crossing function types `func(cur realm, ...)` **cannot** have `mut` parameters or `mut` return types, a func type held in a read-only container included (a view strips `mut` from data, not from a signature) (except a crossing method's `mut *T` receiver when `T` is a struct or array type of `/r/R`, which R3 keeps other realms from holding by value; a `mut` receiver of another type would let `R` write a caller's own variable). Exported realm globals project to `ro(τ)` outside `/r/R`.
  * A non-crossing method of an unexported type may take a `mut` receiver even with an exported name (`Swap`, `Write`): another realm, or any call through a plain interface, reaches it only read-only (D1).
  * A non-crossing method may take a struct or array value receiver with `mut` fields (D3): through a plain interface, or from another realm, it runs read-only (D1).
  * A plain interface is not a `mut` type even when its methods take `mut` data (D7): holding one grants no write, and no realm can implement such a method.
* **Law B2 (No `scoped` Across Realms):** Exported functions/methods of `/r/R` and crossing function types **cannot** take `scoped` parameters (other than their own `cur realm` first parameter) or a `scoped` receiver, nor name `scoped` anywhere in a parameter or result type, including inside a function type (`func(scoped func())`). Only `/p/` packages and same-realm unexported functions accept `scoped func(...)` callbacks.

**Isolation Invariant:** Every `mut` reference reachable inside realm `/r/R` (or inside a `/p/` call made by `/r/R`) points exclusively to either a fresh object or an object owned by `/r/R`.

---

## 5. Surface Syntax & Defaults

| Construct | Syntax | Semantics |
| --- | --- | --- |
| Crossing function | `func Transfer(cur realm, to address, amt int64)` | Enters `/r/R` in `RW(R)`; `cur` is `scoped`. |
| Crossing method (`R`'s type) | `func (c mut *Counter) Inc(cur realm)` | Caller holds `*R.Counter`, calls `c.Inc(cross(cur))`; crossing upgrades `R`'s receiver to `mut`. |
| Non-crossing realm func | `func BalanceOf(addr address) int64` | Enters `/r/R` in `RO`; `/r/R` globals project to `ro`. Fresh locals remain `mut`. |
| Library (`/p/`) mutator | `func (t mut *Tree) Set(k string, v any) bool` | Runs in caller's realm; requires caller to hold `mut *Tree`. |
| Writable variadic | `func join(elem mut ...string) string` | Callee may write the slice; a spread `join(s...)` needs a `mut` `s`; refused in exported realm signatures (Law B1). |
| Library (`/p/`) callback | `func (t *Tree) Iterate(s, e string, cb scoped func(string, any) bool)` | `cb` is non-escaping; accepts lent closures and `mut` method values. |
| Crossing closure (storable) | `var hook func(cur realm, x int)` | Storable in globals/structs; invoked with `hook(cross(cur), x)`. |
| Read-only closure (storable) | `var fmtFn func(int) string` | Storable; cannot capture `cur` or `mut` refs. |
| Mutating interface | `mut io.Writer` | Satisfied by `mut` references or eligible non-reference values (`cannotEnterMutIface`); forbidden across realm boundaries (Law B1). |
| Checked mutable assert | `u, ok := v.(mut *User)` / `w.(mut io.StringWriter)` | Allowed on any `mut I` (including `mut any`) in `RW(P)` or `Poly` mode; $O(1)$ runtime type + owner check. |

**Type inference:** `var` and `:=` infer `mut` from constructors (e.g., `var users = avl.NewTree()` infers `mut *avl.Tree`), keeping ordinary realm code concise.

A local func is inferred `scoped` when it is declared once from a non-crossing literal (or `var f func(...)` then one `f = literal`), is only called or passed to a `scoped` parameter, and is captured only by literals that are themselves scoped. It is then checked exactly as if `scoped` were written. `defer add()` and `defer run(add)` (as well as `defer run(func() { ... })`, for a `scoped func` parameter) are allowed as `defer func() { ... }()` is: what the deferred literal or `add` captures may hold no `realm` and no scoped value but another such local. Stored, returned, reassigned, or of a named func type, it keeps its written type and its literal stays read-only (`interrealm_infer_scoped.go`, `v3_infer_scoped_*.gno`).

A callback may be lent to a func held in a variable (`run := pick(); run(add)`, `f := own; f(add)`, `defer run(add)`), since the type of that variable declares the parameter `scoped`. The type names no owner, so each such call checks the function it enters (`assertLentParams`): `0.9` code, or a parameter not declared `scoped`, is refused, and so is another realm's function (Law B2). The refusal is a panic at run time. An own-realm function or non-`mut` method whose parameters take only `scoped` callbacks (no `mut`) may be held as a value and called this way; one that takes `mut` is still refused as a value.

A func that is stored or returned and changes its own state says so in its type: `func counter() mut func() int`. It is to a closure what `mut *T` is to a struct: it may write what it captured, never a package variable, `cur` or a scoped value (none of which it may capture). The mark cannot be dropped (`func() int`, `scoped func() int`), and Law B1 keeps it inside its realm. Read through a read-only path it cannot be called. A call whose static type does not say `mut` (through `any`, or from gno 0.9) runs the literal read-only. Only a literal makes a `mut func`: a plain func value cannot be widened to one, since `any` or 0.9 code may have hidden its state. Its parameters may be `mut`, never `realm` or scoped, and it may not be crossing.

---

## 6. Formal Core Calculus & Typing Rules

### 6.1 Types & Write Modes

* Mutability: `m ::= ro | mut`
* Scope: `σ ::= esc | scoped`
* Types: `τ ::= base | realm | S_R | ref m τ | fn_σ(τ̄) -> τ | xfn(τ̄) -> τ | iface_m{M̄} | any | mut any`
* Write Mode: `w ::= RO | RW(R) | Poly` (where `Poly` is post-init `/p/` code)
* Predicates:
  * `Esc(τ)` iff `τ` contains no `realm` and no `fn_scoped`.
  * `Crossable(τ)` iff `Esc(τ)` and `τ` contains no `mut` and no foreign realm-pinned `S_R` by value.

### 6.2 Key Typing Rules (`Γ; P; w ⊢ e : τ`)

1. **Globals & `init()`:**
   * During `init()` (both `/r/` and `/p/`), `w = RW(P)` and package globals are writable.
   * Same-realm global in `RW(R)` has its declared type `τ_g` (assignable); in `RO` has `ro(τ_g)`.
   * `τ_g` is `mut` only as written (`var p mut *T`), or when declared without a type from a fresh value (`&T{}`, `T{}`, `make`, `new`) or a call returning `mut`; `var p *T` reads read-only even after `p = &T{}`.
   * Post-init `/p/` globals (`w = Poly`) project via `ro(τ_g)` (read-only); a standard library's own globals keep `τ_g` and stay writable (D7).
   * Foreign realm globals (`R' ≠ P`) project via `ro(τ_g)` (and reject value reads of realm-pinned `S_R'`).
2. **Mutation (`=`, `+=`, `++`, `append`, `copy`, `delete`, map/slice/deref write):**
   * Requires a `mut` place/reference and `Esc(τ_rhs)` for any heap/global/outer-var write.
3. **Fresh Allocation:**
   * `new(S)` / `&S{...}` produces `ref mut S` even in `w = RO` (provided `S` is not a foreign realm-pinned type).
   * `T(x)` to a slice, pointer or map type is `mut` when it allocates (string to slice, untyped `nil`), or when `x` is `mut` and neither type has `mut` below its top level; otherwise it is read-only. Between unnamed types that differ only in marks the conversion is dropped (same TypeID), so `x` keeps its type.
   * Two writable aliases agree on every mark below their top, read-only levels included (`v3SameMarks`): `mut *[]*T` and `mut *[]mut *T` are refused both ways, so a value's static and stored types match (D4). A read-only view may drop marks.
   * A local `var s []T`, with or without `= nil`, is `mut`: it holds no array until `append` allocates one. A package variable follows rule 1 either way.
4. **Closures & Method Values:**
   * `fn_esc` (storable read-only): cannot take `mut` or `scoped` parameters; body checked in `w = RO` with `Esc` captures projected via `ro(·)`.
   * `fn_scoped` (lent callback): body checked in current `w` and full `Γ`; return type must satisfy `Esc`.
   * `xfn` (crossing closure): allowed only in `/r/R`; body checked in `RW(R)` with `cur : realm`; captures must satisfy `Esc` and keep their declared mutability; params/returns must satisfy `Crossable`.
   * Method values `x.M`: read-only method -> `fn_esc`; crossing method -> `xfn`; `mut`-receiver method -> `fn_scoped`. A read-only `/p/` or stdlib method's `mut` parameters stay, as a library function value's do.
   * A non-crossing literal called where it is written, `func() { ... }()` or `defer func() { ... }()`, or passed to a `scoped func` parameter of a `defer` call, `defer run(func() { ... })`, is `fn_scoped`: it runs in its frame's mode with that frame's captures. A deferred one (and any local func passed to a deferred `scoped func` parameter) may not capture a `realm` or `fn_scoped` value (except another such deferrable local func), which its defer record would hold.
   * A non-crossing realm function, method value or method expression whose parameters take `mut` is refused as a value: as one it would run read-only (D1) and could write only fresh objects. Call it by name, or pass a scoped literal that calls it. (One taking only `scoped` callbacks and no `mut` may be held as a value; call-time `assertLentParams` and `ifaceOwn` preserve the caller's mode.)
5. **Non-Escape Enforcement (R2 & R4):**
   * Non-`Esc` expressions (`realm`, `fn_scoped`) are forbidden in `return`, `defer`, `panic`, `&x`, composite literals, outer-var reassignment, and `any` conversion.
6. **Checked Mutable Assert (Bucket B):**
   * `e.(mut *T)` requires `e : mut any` and `w ∈ {RW(P), Poly}`.

---

## 7. Soundness Invariant & VM Crossing Stamp Rule

### 7.1 Heap Invariant

Every heap object `o` has `owner(o) ∈ Realms ∪ {/e/, Fresh}`. In every active stack frame with active writable realm `R_act` (`⊥` in `RO` mode):

1. **Mut-Ownership:** Every local typed `ref mut τ` points to an object `o` with `owner(o) ∈ {R_act, Fresh}`.
2. **Scoped-Confinement:** No heap object ever stores a `realm` or `fn_scoped` value.
3. **R3-Birth:** Every value of realm-pinned type `S_R` was allocated in package `R`.

### 7.2 Crossing Stamp Rule (Closing Adoption Escapes)

At any crossing boundary leaving `RW(A)` (or `/e/` `MsgRun`), any `Fresh` (unreal) object reachable from crossing arguments, crossing return values, or `xfn` closure captures is stamped **`owner = A`** (or `owner = /e/`).

* **Why:** Prevents another realm `B` from adopting a fresh object that `A` still holds via a `mut` pointer or inside a returned crossing closure `xfn`. Because Law B1 guarantees `B` receives the value as read-only, `A`'s `mut` references remain safely owned by `A`.

---

## 8. Invariant Matrix: PR #6495 & PR #6207 Coverage

| Rule / Hazard | PR #6495 / #6207 Mechanism | Interrealm v3 (Static) | Bucket |
| --- | --- | --- | --- |
| **R1: Cross to write & `/p/` isolation** | Runtime `callstart.go` + per-write refusal | `RW`/`RO`/`Poly` modes + `mut` refs + Law B1 | **Static (A)** |
| **R2: Lent callbacks & 5 known limits** | Preprocess marks + `lend.go` + slice walks | `scoped func(...)` in parameter types (deletes `lend.go`) | **Static (A)** |
| **R2: Method values (`x.M`)** | Refused at save/restart or forced read-only | `mut` receiver `x.M` has type `scoped func(...)` | **Static (A)** |
| **R2: Interface dispatch** | Runtime direct-import trust (`machine.go`) | Per-method `mut` (`mut M(...)`) + `mut I` holder (Law B1); `0.9` plain interfaces and unimported library objects keep runtime guards (`plainIfaceMutCall`, `foreignLib`) | **Static (A) + Runtime backstop** |
| **R3: Types stay home** | Runtime birth/copy checks + lint + `foreignHeldType` | Non-constructible/non-copyable outside `R` (incl. defined types) | **Static (A)** |
| **R4: `cur` confinement** | Deploy literal check (`preprocess.go`) + VM guards | `realm` is `scoped`, immutable, non-addressable | **Static (A)** |
| **PR #6207 §5.1d: Confused-deputy arg** | Security guide documentation only | Crossing args are read-only; `any` cannot assert `mut *T` | **Static (A)** |
| **PR #6207: Adoption of `maketx run` funcs** | Known-open (`view_method_value_adopted.txtar`) | Stored funcs are only `fn_esc` or `xfn` + Crossing Stamp | **Static (A)** |
| **Dynamic downcast from `mut any`** | Implicit runtime ownership check on write | Explicit `v.(mut *T)` ($O(1)$ type + `owner ∈ {R_act, Fresh}`) | **Explicit Runtime (B)** |

**Preserved VM Semantics (Untouched):** `rlm.Sub()` in `/p/` methods, `recover()` boundaries (catches out of `/p/`, not across `cross`), and `AssertOriginCall` boundaries on cross-realm closures.

---

## 9. gnovm Implementation Blueprint

1. **Parser, Transpiler & Go Shim (`ast.go`, `transpiler.go`, `gotypecheck.go`):**
   * Parse `mut` and `scoped` qualifiers in type positions; erase them in `gno2go` / Go type-checker shim; lower `v.(mut *T)` to `v.(*T)` for Go while keeping `IsMut` on Gno's `TypeAssertExpr`.
2. **Type Representation (`types.go`, `store.go`, `interrealm_runtime.go`):**
   * `Mut` on `PointerType`, `SliceType`, `MapType`, `InterfaceType` and `Scoped` on `FuncType` are saved with a stored value's type (left out when false, so a type declared in `0.9` code stores the same bytes; a `0.9` realm that holds values of a `0.10` library's types, such as avl nodes, stores their marks and pays for those bytes) and are not part of the `TypeID`; a named type's `mut` form is saved as `RefType{ID, Mut}` (D4).
   * No migration: `0.10` has not shipped, so no chain holds `0.10` types saved without marks. State written by an earlier commit of this work does not load.
   * Memoized linear-time predicates: `isRealmPinned`, `isEscapable`, `roProject`.
3. **Static Checker Pass (`interrealm_check.go`, hooked into `preprocess.go`):**
   * **Pass 1 ($O(|\text{Decls}|)$):** Enforce Law B1, Law B2, and R3 on package boundaries and type declarations.
   * **Pass 2 ($O(|\text{AST}|)$):** Single intraprocedural pass per function checking write modes, `mut` writes, closures/method values, non-escape rules, and `mut any` assertions. Actionable refusal messages in `refusals.go`.
4. **VM Cleanup & Hooks (`op_call.go`, `op_assert.go`, `ownership.go`):**
   * **Delete (Stage 2, after legacy 0.9 retirement):** `lend.go` (loan lists + `sliceMayHoldFunc`) and runtime R3 birth checks; the run-time copy check (§3.3) and direct-import view-only check (`foreignLib`, §11) stay active.
   * **Add:** Crossing Stamp hook at cross boundaries + Bucket B `v.(mut *T)` check in `op_assert.go`.

---

## 10. Verification & Differential Oracle Plan

1. **Stage 1 — Per-Package Opt-In (D2) with Legacy Guards Preserved:** Keep PR #6495's runtime guards (`lend.go`, `byValueReadOnly`, runtime R3 checks) active for legacy (`gno = "0.9"`) packages — and keep `foreignLib` (`directImports`) active for unimported library objects in both `0.9` and `0.10` — while enforcing `interrealm_check.go` + D1 runtime read-only call marks on all opted-in (`gno = "0.10"`) packages.
   * Keep all 757 `zrealm_*` fixtures, all 230 example packages, all integration `TestTestdata` scripts, and all Gas tests green without skips.
   * Run the full Interrealm v3 static & runtime suite (`Interrealm|V3|Mut|Stamp|Scoped`) plus dedicated fixtures covering every bypass route, package-level func literal, cross-boundary D2 call direction, and `stampCrossingReturn` regression.
   * Keep `gnovm/stdlibs/` on `gno = "0.9"`; `TestAppHashCrossrealm38` moves only for the banker pin, to the value D2 gives.
2. **Stage 2 — Future Legacy Retirement (Post-Migration):** Only after on-chain packages migrate to `gno = "0.10"` (and 100,000+ shadow-oracle runs show 0 runtime refusals) may a future hardfork retire `lend.go` and legacy `0.9` runtime guards.
3. **Full Test Suite:**

```bash
go test ./gnovm/pkg/gnolang/ -run Files -short
go test ./gnovm/pkg/gnolang/
go test ./gnovm/cmd/gno/
go test ./gnovm/stdlibs/... ./gnovm/pkg/test/... ./gnovm/pkg/transpiler/...
go test ./gno.land/pkg/sdk/vm/
go test ./gno.land/pkg/integration/ -run TestTestdata
cd examples && go run ../gnovm/cmd/gno test -p 4 ./...
```

---

## 11. Design Decisions D1 & D2 (Review r1)

### D1 — Runtime "Read-Only Code Is Running" Mark

* **Decision:** Adopt a per-call runtime boolean `Machine.v3ReadOnly` (saved/restored on `Frame.LastV3ReadOnly`), backed by non-persisted preprocess AST attributes `ATTR_V3_READONLY` and `ATTR_V3_RO_IF_VALUE` rebuilt at deploy and node restart (zero Amino / storage wire changes).
* **Setting & Clearing:**
  1. During `checkInterrealmV3File`, every escaping `fn_esc` function literal (§6.2) and every non-crossing realm function/method without `mut`/`scoped` parameters or receiver (§5) gets `ATTR_V3_READONLY = true`. Non-crossing realm functions/methods with `mut`/`scoped` parameters or receiver get `ATTR_V3_RO_IF_VALUE = true`: direct own-realm calls (`f(...)`, `x.m(...)`) and `scoped` `mut`-receiver bound method values (`x.m` of type `scoped func(...)`) inherit the caller's mode, while any escapable function, non-`mut` method value, or unbound method expression (`f`, `x.m`, `T.m`) sets `m.v3ReadOnly = true`. Passing a `scoped` callback to a non-direct, non-`scoped` function value checks the callback in `RO` mode so its mode matches the callee's.
  2. In `pushFrameCall`:
     * A crossing call (`withCross`) clears `m.v3ReadOnly = false` for that call.
     * Entering an `ATTR_V3_READONLY` body, or an `ATTR_V3_RO_IF_VALUE` body reached via an escapable function/method value or external/interface call, sets `m.v3ReadOnly = true` and stamps allocations in that stretch with `m.v3Epoch` (`ObjectInfo.v3Epoch`, packed into `IsEscaped`'s alignment padding so `ObjectInfo` size and gas are unchanged).
     * Entering a `/p/` or stdlib function, a direct own-realm call to an `ATTR_V3_RO_IF_VALUE` helper, an own-realm interface call to a method whose receiver carries no write (no `mut` receiver or `mut` fields; `ATTR_V3_MUT_RECV`), or a `scoped` `mut`-receiver bound method value keeps the caller's `m.v3ReadOnly` unchanged.
     * A call through an interface not typed `mut I` to a method whose receiver carries write (`ATTR_V3_MUT_RECV`), a call of a method value taken through one, or a call resolved through an embedded interface field not typed `mut`, sets `m.v3ReadOnly = true`, from checked or `0.9` code alike; only `0.9` code running for a `0.9` realm keeps #6495's rules there.
* **Enforcement:**
  * While `m.v3ReadOnly` (or `m.viewOnly`) is set, `checkMutAssertOwner` (`v.(mut *T)`) refuses every realm-owned object (`owner, owned := m.objectEffectiveOwner(obj); owned == true`) and allows only fresh (`!owned`) objects — directly implementing §7.1 (*"in read-only code, no realm is writable"*).
  * `IsReadonly` and `isExternalRealm` also refuse writes to stored realm objects while `m.v3ReadOnly` is set (allowing only fresh/scratch objects), closing any write-through when an opted-in read-only body calls into a legacy `0.9` `/p/` package.
* **Container Bridge (`any` -> `mut any`):** Arbitrary `any` cannot be converted to `mut any` in user or `/p/` code (closing F-G Route 2). No function is exempt: `avl.Tree` keeps a value stored with `Set(key, value any)` in a read-only slot and one stored with `SetMut(key, value mut any)` in a `mut any` slot, and `GetMut` hands out only the second. Only such `mut any` values may be asserted via `v.(mut *T)`, and D1 ensures `GetMut` + `v.(mut *T)` cannot launder a realm-owned object when invoked from any read-only body or caller-chosen function/method value (closing F-G Route 3 and R2-1).

### D2 — Per-Package Opt-In via `gnomod.toml` (`gno = "0.10"`)

* **Decision:** Gate Interrealm v3 syntax and static checking per package via `gnomod.toml`:
  * `gno = "0.9"` (and omitted version): **Legacy**. Parsed by standard `go/parser` with **no** `ScanTypeQualifiers` / `StripTypeQualifiers` word scanner (so `mut` and `scoped` remain ordinary identifiers — closing F-B), not checked by `interrealm_check.go`, and protected at runtime by PR #6495's full guard set (`lend.go`, `byValueReadOnly`, `directImports`, runtime R3 checks — closing F-A and F-D).
  * `gno = "0.10"` (`GnoVerInterrealmV3`): **Opted-in to Interrealm v3**. Parsed with `ScanTypeQualifiers` / `StripTypeQualifiers`, checked at preprocess/deploy by `interrealm_check.go`, and executed with v3 semantics (Crossing Stamp, Bucket B `v.(mut *T)`, D1 `v3ReadOnly`, static `scoped func` replacing `lend.go` refusals for v3 calls, and `foreignLib` / `directImports` still running view-only on unimported library objects). In a `0.10` package both words are keywords: the deploy gate (`checkQualifierNames`, beside PR #6208's `checkDeclNames`) refuses either used as a name, and preprocess, which re-runs on stored packages at node start, does not repeat the check (rule and migration caveats: `docs/resources/go-gno-compatibility.md`, Reserved identifiers).
  * Single-file VM filetests (`gnovm/tests/files/`) without a `gnomod.toml` may opt in via a `// GNO: 0.10` directive comment. For running whole test suites with the checker forced on across all packages without editing source files, `-v3-check` is supported on both `TestFiles` (`go test ./gnovm/pkg/gnolang/ -run Files -short -args -v3-check`) and `gno test` (`gno test -v3-check ...`).
* **Node Restart & Persistence:** `gnomod.toml` is already stored in each persisted `MemPackage`. At node start (`PreprocessAllFilesAndSaveBlockNodes`) the `0.10` AST attributes are rebuilt from source; the `mut`/`scoped` marks of stored values' types are read back from the store (D4). Stored `0.9` packages using `mut` or `scoped` as identifiers restart identically with zero breakage.
* **Standard Library Placement:** `gnovm/stdlibs/` remains on `gno = "0.9"` in this PR (its one checker exemption, writing its own globals, is D7) while `examples/gno.land/p/nt/avl/v0` opts in to `gno = "0.10"` as the reference opted-in `/p/` package. The sole stdlib change in this branch replaces `OriginSend` banker's `rlm realm` field with an unsaveable `pin any` (`gnovm/stdlibs/chain/banker/banker.gno`, see `pr6580_originsend_banker_pin.md`) so `Banker` stays escapable (`Esc(τ)`) when `chain/banker` migrates to `0.10`. That source change moves `TestAppHashCrossrealm38` away from #6495's value (bisected to `banker.gno`); all non-`banker` `0.9` execution and gas stay identical.
* **Cross-Boundary Calls Between `0.9` (Legacy) and `0.10` (Opted-In):**
  1. **Legacy `0.9` realm -> Opted-in `0.10` `/p/` (e.g., `0.9` realm calling `p/nt/avl/v0`):** Allowed. The `0.9` caller is not statically v3-checked, so it may call `0.10` `/p/` functions (including `mut`-receiver methods and `scoped func` callbacks) using ordinary `0.9` syntax. Runtime safety is preserved because: (a) `markNonEscParams` marks `scoped` parameters as non-escaping so `lend.go` lends inline literal callbacks from `0.9` callers identically to PR #6495, (b) `byValueReadOnly` and `IsReadonly` still guard the `0.9` caller's frames, and (c) D1's `m.viewOnly || m.v3ReadOnly` check in `checkMutAssertOwner` blocks `v.(mut *T)` laundering if the `0.9` caller is in read-only/view-only mode.
  2. **Opted-in `0.10` realm -> Legacy `0.9` `/p/` or stdlib:** Allowed. Because `0.9` `/p/` signatures carry no `mut`/`scoped` annotations, the `0.10` caller can pass read-only or mutable references into `0.9` `/p/` functions without false-positive deploy refusals, while runtime safety is preserved because: (a) D1's `m.v3ReadOnly` propagates into `/p/` and stdlib calls and causes `IsReadonly` / `isExternalRealm` to refuse any write to a stored realm object while the `0.10` caller is in a read-only body, and (b) PR #6495's `byValueReadOnly` / `lend.go` / `directImports` guards remain active inside legacy `0.9` `/p/` frames (so a callback passed into a `0.9` `/p/` cannot smuggle ambient write authority).
  3. **Legacy `0.9` realm <-> Opted-in `0.10` realm:** Both directions cross a realm boundary via `cross(cur)` (or enter non-crossing read-only). Crossing calls stamp fresh objects (Crossing Stamp) and clear `v3ReadOnly`; non-crossing calls enter read-only (`enterReadOnly` / `v3ReadOnly`), preserving R1–R4 in both directions.
  4. **`cur` handed to a `0.9` `realm` parameter:** not refused. The `0.9` code can read it, but storing it ("cannot persist realm value") or crossing with it from another frame ("cross: rlm is not the current cur") fails at run time.
  5. **A `0.9` call's result is `mut`** only if every reference its argument types reach is `mut` (`pure09Arg`): a `0.9` function could otherwise hand back a writable path into a read-only argument.
  6. **A `mut` parameter erased by `0.9` code:** a `0.10` function or method with `mut` parameters, reached through a value or interface whose static type lacks those marks (`CallExpr.valueFT`), runs read-only (`mutErasedCall`) when the call is written in `0.10` code, however the value was reached, a library variable included; a call written in `0.9` code follows #6495's rules (item 8).
  7. **Inside a `0.10` read-only stretch** a conversion of a read-only or stored value is allowed: the write guard, not the conversion, refuses any later write.
  8. **`mut` binds `0.10` code only.** A `0.10` caller that hands a read-only reference to `0.9` code trusts that code with it, as it does by calling it: that code may write the caller's own data. Keeping it read-only there would need a mark on each reference at run time, checked on every write; no other realm gains from the write. R1–R4 still keep every other realm's data out of reach; a read-only stretch writes no stored object and sets no param, and a library function taking no `mut` or `scoped` reference, entered through a value, sets no param of the caller's realm (`libByValueRO`), as R2c has it for `0.9` code; this holds for the whole stretch it runs, scoped literals included. A local set once to a library function, or a method expression, called in place counts as called by name (#6495 R2.2).


### D3 — A Value Receiver Is a Copy; `f(g())` and `:=` Re-Use Follow the Ordinary Rules

* **Value receiver:** `x.m()` with `func (s S) m()` copies `x` into `s`, so it is checked like passing that copy as an argument. Through a read-only holder the copy is a read-only view, and a view of a struct with by-value `mut` fields cannot stand in for `S`. The call, the method value `x.m`, and putting such a view (or a non-`mut` pointer to it) into an interface are refused; the remedy is a pointer receiver or a `mut` reference. This holds even for a method that only reads.
* **Value receiver writing through a `mut` field:** such a method may satisfy a plain interface, but a call through it runs read-only (D1), whatever package declares it (`v3_valrecv_iface_mut_refused.gno`). Write through a direct call or `mut I` (`v3_valrecv_iface_mut_ok.gno`).
* **`f(g())`:** each result of `g` is checked against its own parameter of `f`, variadic tail included.
* **`a, b := x, y` re-using a name of the same block** is an assignment to that name, so it keeps the name's first type.

### D4 — Marks Are Saved With the Type and Compared Exactly Inside a Func Type

* **Stored:** a value's type is saved with its `mut`/`scoped` marks, so a restarted node answers every assertion as the node that ran the deploy did. No `0.10` package exists on any chain, so there is nothing to migrate; `0.9` types have no marks and encode as before.
* **Run time:** a type written in an expression (`a.(mut *T)`, `a.(func() mut *T)`, `map[K]mut V`) is built with its marks (`OpPointerType` for the `mut` forms), and an assertion or type-switch case whose shape matches also needs matching marks.
* **Exact inside a func type:** a func value flows only to a func type with the same inner marks. A looser view (`func() mut *T` held as `func() *T`) could be undone through `any`. The looser rule stays where nothing can undo it: a method measured against an interface may return more and take less than the interface asks. A plain func may still be passed where a `scoped` one is wanted.
* **Alternative refused:** rebuilding marks from source on load covered named types and package variables only, and needed a refusal for unnamed structs with an embedded `mut` field; saving the marks removes both.

### D5 — A Plain Interface May Carry a Lent Callback

* **Rule:** a non-`mut` interface method may take a `scoped func` whose own parameters and results carry no `mut`, `scoped` or `realm`, e.g. `Each(cb scoped func(k string, v any) bool)`. The callback is checked in its writer's mode, as through a `mut` interface. A `realm` and any other scoped parameter still need `mut I`; `mut` data and a `mut` receiver follow D7.
* **Why:** iterating through a read-only view (`rotree`, `pager`) otherwise needs a `mut` holder: a write ticket just to read.
* **Why it is safe:** checked code can only call the callback while the call lasts, so the object's author chooses when and with what it runs, which returning data to a loop already gives. A realm cannot offer such a method (Law B2). Checked code cannot pass a method that takes a plain `func` as one that takes a lent one. Unchecked (`0.9`) code can make that conversion unseen, and could then keep the callback (return it, to be replayed later with the lender's write access), so a checked call marks the parameters that receive a scoped value (`CallExpr.lentParams`) and the function actually entered must be checked code that declares them `scoped` (`assertLentParams`; refused at deploy when the callee is known). An object of a library the calling realm does not import still runs view-only (#6495's run-time `foreignLib` rule) — trust follows the method's code package and `/p/` borrow occurs only when the method's package owns the receiver: its callback fills locals but writes no state, and any heap box written through a `mut` data parameter (D7) is marked and refused if stored (R2.5) unless copied out. `TestInterrealmV3PlainIfaceCallback` and `TestV3ForeignLibPOwned` pin each case.
* **Kept strict:** a `realm` value lets its holder act as the realm, so handing one to an object the caller picked stays refused.
* **The receiver counts:** a value that holds a lent callback is lent to the method it is the receiver of. The checker refuses a 0.9 method on such a receiver, and types the method value `x.M` as `scoped`, so it cannot be kept either.
* **Also follows:** a method that takes a lent callback meets a plain interface method that takes an ordinary `func` (it promises more than asked); a callback handed through that interface is checked read-only.

### D6 — A Private `cur` Helper May Pass `mut`

* **Rule:** an unexported realm function or method whose first parameter is `cur realm` may take and return `mut` types, e.g. `func find(cur realm, k string) mut *User`. It can only be called by name with `cur`: calling it with `cross(cur)`, or using it as a value (assigned, passed, returned, a method value or a method expression), is refused. Scoped parameters stay refused (Law B2), and so does every exported or function-literal crossing signature.
* **Why:** a realm could already write through `func bump(cur realm)`, but could not factor out a lookup that hands back writable state without a `mut any` detour.
* **Why it is safe:** the name is package-private, a `cur` exists only inside a crossing call into this realm, and a crossing function type that carries `mut` cannot be written as a type, so the call always runs in the realm's own writing frame. `TestInterrealmV3PrivateCurHelper` pins each case.
* **Alongside:** an element of an array value keeps the array's own `mut` marks (a local `[1]mut *T` is writable; a read-only view of one is not).

### D7 — Rules for the Standard Library's Move to `0.10`

* A plain interface may hold a value with `mut`-receiver methods or value receivers with `mut` fields; calls and method values through it, or through an embedded plain field, run read-only. A plain interface method may take `mut` data, which only library code or the caller's own realm can receive (Law B1). A standard library writes its own globals after init; a `/p/` package does not. The test loader reads a stdlib's `gnomod.toml`. Rules and soundness: `pr6580_v3_stdlib_migration.md`.
