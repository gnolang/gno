# Interrealm v3: A Static Type-Safe Specification for Cross-Realm Isolation

> **Status:** Draft Specification (implemented on `dev/maxwell/interrealm-v3`, stacked on PR #6495)
> **Related Documents:** [ADR: Interrealm v3](../../gnovm/adr/interrealm_v3_static.md) · [PR #6495 Interrealm Whitepaper](./gno-interrealm-whitepaper.md) · [PR #6495 Cross-to-Write ADR](../../gnovm/adr/pr6495_cross_to_write.md)

## Abstract

Gno realms (`gno.land/r/...`) are Go packages with persistent on-chain state that can freely share live object references across trust boundaries. PR #6495 established four interrealm security rules — **R1 Cross to write**, **R2 Code that arrives as a value**, **R3 Types stay home**, and **R4 The ticket stays in its call** — and enforced them primarily at runtime through frame-mode tracking (`callstart.go`), dynamic callback loans (`lend.go`), direct-import interface heuristics (`machine.go`), and runtime copy/birth checks (`alloc.go`).

**Interrealm v3** lifts the interrealm security model from runtime guards into a **modular, linear-time ($O(N)$) static type system**. By adding just **two contextual type qualifiers** — transitive `mut` (making references read-only by default) and `scoped` (unifying non-escaping callbacks and `realm` tokens) — together with **two realm boundary laws** and static **R3 realm-pinned value types**, Interrealm v3 statically eliminates all Bucket A interrealm violations at compile/deploy time without requiring Rust-style lifetimes (`'a`) or a borrow checker, and with zero Amino wire-format changes.

For untyped heterogeneous containers (`any`, e.g., `avl.Tree`), where Gno currently lacks generics, Interrealm v3 introduces one explicit, opt-in $O(1)$ runtime primitive — **`v.(mut *T)`** on `mut any` — paired with the **Crossing Stamp** rule at crossing boundaries. PR #6495's dynamic callback loans (`lend.go`, runtime loan maps, slice-argument scans) and `byValueReadOnly` no longer run for `0.10` packages (they stay for `0.9` packages), while #6495's direct-import check (`foreignLib`) still keeps unimported library objects reached through an interface or value in view-only mode (whether their receiver is fresh or package-owned).

---

## 1. Motivation: From Runtime Guards to Static Soundness

In Go, packages share one trust domain. On gno.land, every package can have a different, potentially adversarial author, yet realms still pass live pointers, slices, maps, interfaces, and closures to one another.

PR #6495 closed the major cross-realm authority loopholes of Gno v0.9, but enforcing those rules primarily at runtime carried four structural costs:

1. **Late failure on-chain:** Mistakes that are completely decidable from declared types and a single function's body (mutating a read-only parameter, storing a writing callback, copying a foreign realm's struct, escaping `cur`) compiled cleanly and panicked only when a live transaction hit that code path.
2. **Syntactic heuristics & five known limits:** Without type-level non-escape annotations, PR #6495's `lend.go` inferred callback loans syntactically from call-site shapes. That left five documented ergonomic limits:
   - Reassigned local variables or package variables lent nothing.
   - Calling a method on a library-owned global (`lib.Default.Each(func...)`) was refused.
   - Calling a local helper inside a lent callback literal was refused.
   - Bound method values (`c.Add`) could never write, even when passed directly to a synchronous iterator.
   - Plain functions/helpers could not compose cleanly with crossing mutators across call boundaries.
3. **Runtime VM complexity & allocation overhead:** Maintaining per-machine loan maps (`Machine.lends`), frame loan tokens (`Frame.lendTok`), variadic slice walks (`sliceMayHoldFunc`), direct-import interface trust caches (`PackageNode.directImports`), and runtime R3 copy/birth checks added both attack surface and per-call allocations.
4. **Confused-deputy argument hazard (PR #6207 §5.1d):** Without read-only-by-default types across crossing boundaries, a caller could pass a realm a pointer to one of the realm's *own* stored objects as an argument; if the realm mutated that argument, it acted as a confused deputy against its own state.

Interrealm v3 addresses all four by making write authority and non-escape part of the static type system.

---

## 2. Design Principles & The Two-Bucket Model

Interrealm v3 is built on four non-negotiable engineering constraints:

1. **Modular, Separate, $O(N)$ Checking:** Every package is checked using only its own AST and the declared signatures of imported packages. No whole-program call graph, no interprocedural fixpoint across packages, and deterministic behavior across all validators.
2. **Zero Borrow-Checker Ergonomic Tax:** Because Gno is garbage-collected and single-threaded per transaction, aliasing within a single realm is safe. Interrealm v3 does **not** introduce lifetimes (`'a`), borrow splitting, or aliasing-XOR-mutability.
3. **Zero Wire-Format Impact:** All qualifiers (`mut`, `scoped`) are purely compile-time / type-system metadata. Persisted `ObjectInfo` layout and Amino serialization are 100% unchanged (`TestCodecParity_Gnolang`: 29/29).
4. **Explicit Two-Bucket Boundary:**
   - **Bucket A (Static, 0 runtime cost):** Cross-to-write (R1), transitive read-only/mutability, non-escaping callbacks & bound mutating method values (R2), Option A interfaces (with #6495's `foreignLib` check still keeping unimported library objects view-only), realm-pinned value types (R3), `cur` confinement (R4), and confused-deputy argument protection.
   - **Bucket B (Explicit Runtime, $O(1)$):** Recovering write permission from an untyped container (`mut any`) via `v.(mut *T)`. Like Go's `v.(T)` or Rust's `RefCell::borrow_mut()`, the runtime check is **explicit at the exact source expression** — never a hidden trap on an ordinary assignment.

---

## 3. Surface Syntax & Type Qualifiers

Interrealm v3 introduces two keywords valid in type positions: **`mut`** and **`scoped`**; a `0.10` package cannot use either as a name (see [Reserved identifiers](go-gno-compatibility.md#reserved-identifiers)). They are scanned and attached to Gno AST nodes in `gnovm/pkg/parser/qual.go` and `gnovm/pkg/gnolang/go2gno.go`, and erased cleanly when lowering to Go for `go/types` compatibility (`gnovm/pkg/transpiler/transpiler.go`, `gnovm/pkg/gnolang/gotypecheck.go`).

### 3.1 Transitive Mutability (`mut` vs. Read-Only by Default)

Every reference-bearing type is **read-only by default**:

| Default (Read-Only) | Mutable | Meaning |
| --- | --- | --- |
| `*T` | `mut *T` | Pointer to read-only vs. writable `T` |
| `[]T` | `mut []T` | Slice with read-only vs. writable elements |
| `map[K]V` | `mut map[K]V` | Map with read-only vs. writable entries |
| `I` (interface) | `mut I` | Interface with read-only vs. mutating methods |
| `any` | `mut any` | Untyped value; only `mut any` permits `v.(mut *T)` |
| `func(...)` | `mut func(...)` | Func that cannot vs. can change its own captured state ([§3.4](#34-funcs-with-their-own-state-mut-func)) |

**Key rules:**
- **Implicit Subtyping (`mut -> ro`):** A `mut *T` implicitly coerces to `*T` (and similarly for `mut []T -> []T`, `mut map[K]V -> map[K]V`, `mut I -> I`, `mut any -> any`); `mut func` is the exception (§3.4). Coercing `ro -> mut` is always a compile-time error. A `mut I` may narrow to any plain interface it satisfies; a `mut`-receiver method then reached through the plain interface runs read-only.
- **Deep (Transitive) Read-Only Projection (`ro(τ)`):** Dereferencing, field-selecting, or indexing through a read-only reference recursively projects the result through `ro(τ)`. Even if a struct declares `type Holder struct { Items mut []int }`, accessing `h.Items` through `h *Holder` yields `[]int` (read-only), closing the shallow-copy aliasing loophole.
- **Type Inference:** `var` and `:=` infer `mut` from constructors and fresh allocations (`b := &Box{}` has type `mut *Box`; `var t = avl.NewTree()` infers `mut *avl.Tree`), keeping everyday realm code clean.
- **Option A Interfaces:** Methods on an ordinary interface `I` are read-only unless they are crossing (`cur realm`). Mutating interface methods require a `mut I` receiver, which is forbidden across exported realm boundaries (Law B1). An ordinary interface method may still take a lent callback (`cb scoped func(...)` with plain parameters and results) or a `mut` data parameter (rule (b)), so read-only views and codecs work cleanly; a method that takes a `realm` or returns `mut` needs `mut I`. For objects of a library the calling realm does not import, PR #6495's runtime direct-import check (`foreignLib`) still runs view-only — trust follows the method's code package and a `/p/` borrow occurs only when the method's package owns the receiver — so an unimported library cannot write realm state via a lent callback or persist a mutated heap box without an explicit copy.

### 3.2 Scoped / Non-Escaping Types (`scoped`)

A `scoped` value is confined to the dynamic extent of its enclosing call frame. It is **statically rejected** in every escape position:

- `return` statements
- `defer` statements (except calling a literal/deferrable local in place — `defer func() { ... }()`, `defer add()` — or passing a non-crossing literal/deferrable local to a `scoped func` parameter of a deferred call, `defer run(func() { ... })`, provided it captures no `realm` and no outer `scoped` value)
- `panic(...)` arguments
- address-of `&x`
- composite literals (structs, slices, arrays, maps)
- assignment to package globals or outer-scope variables
- conversion to `any` or any non-scoped interface
- passing to a non-`scoped` function parameter

`scoped` unifies two previously separate rules into one mechanism:

1. **R4 (`realm`):** The built-in `realm` type (`cur`) is inherently `scoped`, immutable, and non-addressable.
2. **R2 (`scoped func(...)`):** Synchronous callbacks (such as `avl.Tree.Iterate`) declare `cb scoped func(...)`. A caller may pass a closure that mutates captured realm state or local variables, OR a bound mutating method value (`c.Add`), with **zero runtime loan tracking**.

```go
// In gno.land/p/nt/avl/v0/tree.gno:
func (tree *Tree) Iterate(start, end string, cb scoped func(key string, value any) bool) bool

// In a realm's crossing function:
func SumPositive(cur realm) int {
    total := 0
    tree.Iterate("", "", func(k string, v any) bool {
        if n := v.(int); n > 0 {
            total += n // writes captured local; statically safe because cb is scoped
        }
        return false
    })
    return total
}
```

### 3.3 Explicit Bucket B Assertion (`v.(mut *T)`)

```go
// On `mut any` in RW(R) or Poly mode:
u, ok := raw.(mut *User) // valid: checks concrete type *User AND owner(u) ∈ {R_act, Fresh}
u := raw.(mut *User)     // valid: panics on type or owner mismatch

// Compile-time errors:
var plain any = x
_ = plain.(mut *User)    // REJECTED: plain `any` is read-only; requires `mut any`
```

### 3.4 Funcs With Their Own State (`mut func`)

A func literal that is stored or returned is read-only, because it can run after the call that made it. One that changes its own state says so in its type. `mut func` is to a closure what `mut *T` is to a struct:

```go
var next mut func() int = counter()

func counter() mut func() int { // without `mut`: refused, "cannot mutate read-only reference c"
    c := 0
    return func() int { c++; return c }
}

func Take(cur realm) int { return next() } // 1, then 2, ...
```

- **Writes:** it may write the variables it captured, and through the `mut` references it captured. It may not write package variables, nor capture `cur` or a `scoped` value.
- **The mark cannot be dropped:** a `mut func() int` is not usable as `func() int` or `scoped func() int`. A call that hides the mark (through `any`, or from gno 0.9 code) runs the literal read-only.
- **Read-only paths:** a `mut func` reached through a read-only reference cannot be called, as a `mut *T` field reached that way cannot be written through.
- **Only a literal makes one:** a plain func value never becomes a `mut func`, since `any` or 0.9 code may have hidden its state. Wrap it instead: `func() int { return f() }`.
- **Signature:** its parameters may be `mut`, but not `realm` or `scoped`, and it cannot be a crossing function.
- **Boundary:** Law B1 keeps it inside its realm.

A local func that is only called, deferred, or lent to a `scoped` parameter needs no mark: it is inferred `scoped`.

---

## 4. The Two Realm Boundary Laws & R3

Because Gno permits aliasing within a single realm, soundness without lifetimes hinges on two structural boundary laws checked in **Pass 1** on every package's declarations:

### Law B1 — No `mut` Across Realm Boundaries

Exported functions and methods of a realm `/r/R`, and all crossing function types `func(cur realm, ...)`, **must not** contain `mut` in any parameter or return type (deeply checked via `ContainsBoundaryMutType`, respecting `ro` projection past read-only indirections).

- **Sole exception:** The receiver of an exported crossing method `func (c mut *Counter) Inc(cur realm)` when `Counter` is declared by `/r/R` itself. Callers outside `/r/R` hold `*R.Counter` (read-only); invoking `c.Inc(cross(cur))` crosses into `/r/R` and upgrades `c` to `mut *Counter` inside `RW(R)`.
- **Private helper:** An unexported function or method of `/r/R` that takes `cur realm` may take and return `mut` (`func find(cur realm, k string) mut *User`). It is callable only by name with `cur`, never with `cross` or as a value, so it always runs inside `RW(R)`.
- **Globals:** Exported variables of `/r/R` project through `ro(τ)` when read from any other package.

### Law B2 — No `scoped` Across Realm Boundaries or Returns

- Exported functions and methods of `/r/R` and all crossing function types **must not** accept `scoped` parameters (other than their own `cur realm` first parameter). This reaches function types inside the signature: an exported realm function may neither take nor return `func(scoped func())`.
- **No function** (in `/r/` or `/p/`) may return a `scoped` type (`realm` or `scoped func(...)`).
- Only `/p/` libraries and same-realm unexported functions may take `scoped func(...)` parameters.

### R3 — Realm-Pinned Value Types

Any `struct` or fixed-size array `[N]T` defined in a realm `/r/R` (or transitively containing one by value) is **realm-pinned** to `/r/R`. Outside `/r/R`, the static checker rejects:

- `type Evil R.Struct` (defined types wrapping a foreign realm struct/array)
- `type Alias = R.Struct` used in value position
- Composite literals `R.Struct{...}`, zero-value declarations `var s R.Struct`, and dereference copies `c := *p`
- Struct fields, array elements, slice elements `[]R.Struct`, map keys/values, parameter/return types, and type assertions `x.(R.Struct)` holding `R`'s pinned type by value.

External code may only hold and pass **`*R.Struct`** (pointers). Anonymous structs (`struct{ N int }`) and `/p/` structs are not realm-pinned and pass freely by value.

---

## 5. Formal Type System & Static Semantics

### 5.1 Syntax of Types and Modes

```
Mutability:   m  ::=  ro | mut
Scope:        σ  ::=  esc | scoped
Write Mode:   w  ::=  RO | RW(R) | Poly
Types:        τ  ::=  base
                   |  realm
                   |  S_R                  (struct / [N]T defined in realm R)
                   |  ref m τ              (*T, []T, map[K]V with mutability m)
                   |  fn_σ(τ̄) -> τ̄         (non-crossing function / closure)
                   |  mut fn(τ̄) -> τ̄       (closure that may write its captures)
                   |  xfn(τ̄) -> τ̄          (crossing function: first param is `cur realm`)
                   |  iface_m{M̄}           (interface with mutability m)
                   |  any | mut any
```

Where write modes are assigned per function body:
- **`RW(R)`**: Crossing functions/methods of realm `R`, `init()` of package `P` (both `/r/` and `/p/`), and unexported helpers of `R` called by name within `RW(R)` that take `cur realm` (they may write `R`'s globals) or `mut`/`scoped` parameters or receiver (they write what they are handed).
- **`RO`**: Exported non-crossing functions/methods of realm `R`, other unexported ones, and bodies of escapable (`fn_esc`) closures.
- **`Poly`**: Post-`init` functions/methods of pure `/p/` packages and stdlib packages (they run in whichever caller's realm invokes them; their own globals are read-only, while `mut` parameters carry the caller's write authority).

### 5.2 Core Predicates

1. **Deep Read-Only Projection `ro(τ)`:**
   - `ro(mut *T) = *T`, `ro(mut []T) = []T`, `ro(mut map[K]V) = map[K]V`, `ro(mut I) = I`, `ro(mut any) = any`
   - `ro(struct{ f_i : τ_i }) = struct{ f_i : ro(τ_i) }`
   - `ro([N]τ) = [N]ro(τ)`
   - `ro(mut fn)` is a func that cannot be called or used as a plain `fn`
   - Read-only refs, primitives, `realm`, `fn_σ`, `xfn` are fixed points.
2. **Escapability `Esc(τ)`:** Holds iff `τ` contains no `realm` and no `fn_scoped` (stopping at function parameter/result signatures only where non-escaping values could be carried out).
3. **Crossability `Crossable(τ)`:** Holds iff `Esc(τ)` AND `τ` contains no reachable `mut` qualifier (under `ContainsBoundaryMutType`) AND no foreign realm-pinned `S_R` by value.

### 5.3 Typing Rules (`Γ; P; w ⊢ e : τ`)

1. **Package Globals:**
   - If `P` is in `init()`: global `g : τ_g` is writable (`mut` place).
   - If `g` belongs to current realm `R` and `w = RW(R)`: `g` has type `τ_g` and is writable.
   - If `g` belongs to current realm `R` and `w = RO`: `g` projects to `ro(τ_g)` and is not assignable.
   - If `g` belongs to a `/p/` package and `w = Poly`: `g` projects to `ro(τ_g)` and is not assignable.
   - If `g` belongs to a foreign realm `R' ≠ P`: `g` projects to `ro(τ_g)` and is not assignable (and value reads of `S_R'` are rejected by R3).
2. **Fresh Allocation:**
   - `&T{...}`, `new(T)`, `make([]T, ...)`, `make(map[K]V)` produce `mut *T`, `mut []T`, `mut map[K]V` even in `w = RO` (fresh scratch objects are always locally mutable), provided `T` is not a foreign realm-pinned type.
3. **Mutation Operations (`=`, `+=`, `++`, `--`, `append`, `copy`, `delete`):**
   - Assigning to `*p`, `p.f`, `s[i]`, `m[k]` requires `p : mut *T`, `s : mut []T`, `m : mut map[K]V`.
   - `append(s, ...)`, `copy(dst, src)`, `delete(m, k)` require `s`/`dst` to be `mut []T` and `m` to be `mut map[K]V`.
   - Writing any value into a heap location, global, or outer variable requires `Esc(τ_rhs)`.
4. **Closures & Method Values:**
   - **Escapable closure (`fn_esc`):** Checked in `w = RO`; all captured variables must satisfy `Esc` and are projected via `ro(·)`. Cannot mutate outer variables or globals.
   - **State-changing closure (`mut fn`):** A literal whose expected type is `mut func(...)`. Captures must satisfy `Esc` and retain their declared mutability; captured variables are writable. Package globals are read-only, as in `w = RO`.
   - **Scoped closure (`fn_scoped`):** Allowed only when expected by a `scoped func(...)` target (e.g., argument to a `scoped` parameter or immediately invoked literal). Checked in the enclosing mode `w` with full `Γ`; return types must satisfy `Esc`.
   - **Crossing closure (`xfn`):** Allowed only in `/r/R` (or `*_test.gno`). Checked in `w = RW(R)` with `cur : realm`; captures must satisfy `Esc` and retain their declared mutability; parameters and results must satisfy `Crossable` (Laws B1/B2).
   - **Bound method values (`x.M`):**
     - `M` has read-only receiver -> `x.M` has type `fn_esc`; a `/p/` or stdlib `M` keeps its `mut` parameters, as its function value would.
     - `M` is crossing -> `x.M` has type `xfn`.
     - `M` has `mut` receiver -> `x.M` has type `fn_scoped` (requires `x` to be `mut`, and cannot escape).
5. **Bucket B Type Assertion:**
   - `e.(mut *T)` (and `e.(mut []T)`, `e.(mut map[K]V)`, `e.(mut I)`) is well-typed iff `e : mut any` and `w ∈ {RW(P), Poly}`.

---

## 6. Dynamic Semantics: Crossing Stamp & Bucket B

### 6.1 Heap Ownership Invariant

At every execution step in active writable realm `R_act` (`⊥` when in `RO` mode), every heap object `o` has an effective owner `owner(o) ∈ Realms ∪ {/e/, Fresh}`:

- **Persisted (`o.GetIsReal()`):** `owner(o) = o.ObjectID.PkgID`.
- **Cross-stamped (`m.crossOwners[o]`):** `owner(o) = m.crossOwners[o]`.
- **Unstamped unreal object:** `owner(o) = Fresh`.

### 6.2 The Crossing Stamp Rule

Whenever execution crosses out of a writable realm `RW(A)` (or ephemeral `/e/` `MsgRun`) via:
1. Crossing call arguments (`op_call.go:doOpCall`),
2. Crossing call return values (`op_call.go:doOpReturn`, `doOpReturnAfterCopy`, `doOpReturnFromBlock`), or
3. Crossing closure (`xfn`) captures leaving `A`,

the VM runs an **iterative, cycle-safe worklist traversal** (`Machine.stampCrossingValues` in `interrealm_runtime.go`) over the outgoing values and records `m.crossOwners[o] = A` for every reachable `Fresh` (unreal, unstamped) heap object `o`.

**Why `Machine.crossOwners` instead of mutating `ObjectInfo.ID.PkgID`?**
Keeping the Crossing Stamp in a lazy per-`Machine` map leaves `ObjectInfo.ID.PkgID`, `FinalizeRealmTransaction`, storage persistence, and `AppHash` completely untouched, while ensuring an iterative worklist handles arbitrarily deep linked structures without Go stack overflow.

**Why the Crossing Stamp is essential for soundness:**
Suppose realm `A` creates a fresh object `x := &Entry{}`, keeps a `mut *Entry` pointer to `x` inside `A`, and passes `x` (as read-only `*Entry`) across a crossing call into realm `B`. Without the Crossing Stamp, `x` would still look `Fresh` inside `B`; if `B` stored `x` into a `mut any` container and asserted `v.(mut *Entry)`, `B` could mutate `A`'s object. Because the Crossing Stamp marks `m.crossOwners[x] = A` the moment `x` crosses out of `A`, `B`'s `v.(mut *Entry)` sees `owner(x) == A ≠ B` and rejects it in $O(1)$.

### 6.3 Bucket B Runtime Check (`v.(mut *T)`)

In `op_expressions.go` (`doOpTypeAssert1` / `doOpTypeAssert2`), when `TypeAssertExpr.isMut` is true:
1. Perform the standard concrete/interface type check.
2. Call `checkMutAssertOwner(m, xv)` (`interrealm_runtime.go`), which extracts the backing `Object` of `xv` and checks in $O(1)$:
   - If `owner == Fresh`: **succeed**.
   - If `owner.IsImmutablePkg() && m.Stage == StageRun`: **fail** (`/p/` or stdlib globals are immutable post-init).
   - If `m.Realm == nil || m.viewOnly`: **fail**.
   - Otherwise: **succeed iff `owner == m.Realm.ID`**.

In comma-ok form (`u, ok := v.(mut *T)`), a failed owner check returns `(nil, false)`; in single-value form (`u := v.(mut *T)`), it panics cleanly.

---

## 7. Patterns & Idioms

### 7.1 Realm Gate + Read-Only View

```go
// gno.land/r/demo/counter
package counter

type Counter struct {
    N int
}

var Global = &Counter{N: 0} // inferred `mut *Counter` inside counter; projects to `*Counter` outside

func (c mut *Counter) Inc(cur realm) { c.N++ } // crossing gate (Law B1 exception for own type)
func (c *Counter) Value() int        { return c.N } // read-only getter, callable anywhere
```

### 7.2 Library (`/p/`) Mutators & `scoped` Callbacks

```go
// gno.land/p/nt/avl/v0/tree.gno
func (tree mut *Tree) Set(key string, value any) (updated bool)        // stored read-only
func (tree mut *Tree) SetMut(key string, value mut any) (updated bool) // stored writable
func (tree *Tree) Get(key string) (value any)
func (tree mut *Tree) GetMut(key string) (value mut any, exists bool)  // SetMut values only
func (tree *Tree) Iterate(start, end string, cb scoped func(key string, value any) bool) bool
```

### 7.3 Solving All Five PR #6495 Known Limits

Interrealm v3 lifts these limits of PR #6495, with the exceptions each row names (pinned in `TestInterrealmV3SolvesPR6495KnownLimits` and `v3_infer_scoped_*.gno`):

| PR #6495 Known Limit | Interrealm v3 Resolution |
| --- | --- |
| 1. Reassigned local/package var lends nothing | `each := lib.Each; each(cb)`, `run := pick(); run(cb)`, package variables, and `f := own; f(cb)` (for own-realm functions taking only `scoped` callbacks) all work because the callee's static type declares the parameter `scoped`; runtime `assertLentParams` rejects `0.9` or foreign-realm targets. |
| 2. `lib.Default.Each(func...)` refused | `Default.Each` has a read-only receiver and `cb scoped func(...)`; works statically. |
| 3. Local helper inside lent literal refused | A local func only ever called, deferred, or lent to a `scoped` parameter is inferred `scoped`, so `add := func() { n++ }` works inside `cb`, in `defer add()`, and in `defer run(add)` / `defer run(func() { n++ })` as long as it captures no `cur` and no outer lent callback. One that is stored, returned or reassigned is not inferred, and stays read-only. |
| 4. Bound method values (`c.Add`) never write | `c.Add` on `c mut *Counter` has type `scoped func(...)`, so `Each(c.Add)` works while `return c.Add` is rejected; `f := t.Each; f(cb)` works for both concrete and interface `t` (with runtime `assertLentParams`). |
| 5. Composing `p/` mutating helpers with crossing mutators | `mut *T` parameters compose cleanly inside `RW(R)` and `Poly` without runtime surprises. |

### 7.4 Heterogeneous Container Mutation (Bucket B)

```go
func Open(cur realm, user string) { accounts.SetMut(user, &Account{}) } // Set would store it read-only

func Credit(cur realm, user string, delta int64) {
    if raw, ok := accounts.GetMut(user); ok {
        acc := raw.(mut *Account) // explicit O(1) type + owner check
        acc.Balance += delta
    }
}
```

### 7.5 Confused-Deputy Protection (PR #6207 §5.1d)

```go
// Attacker passes victim's own pointer back into victim's crossing function:
func Process(cur realm, arg *Account) {
    arg.Balance = 0 // COMPILE ERROR: cannot mutate read-only reference `*Account`
}
// Even if `arg` is `any`, `arg.(mut *Account)` is a COMPILE ERROR because `arg` is not `mut any`.
```

---

## 8. Soundness Proof Sketch & Security Matrix

### 8.1 Preservation Invariants

By structural induction over execution steps:

1. **Mut-Ownership Invariant:** Every value typed `ref mut τ` in an active frame points to an object `o` with `owner(o) ∈ {R_act, Fresh}`.
   - *Base cases:* Fresh allocations have `owner = Fresh`; same-realm globals in `RW(R)` have `owner = R = R_act`; Bucket B `v.(mut *T)` checks `owner ∈ {R_act, Fresh}` at runtime.
   - *Inductive step:* Crossing into `R'` cannot carry `mut` args (Law B1), and fresh objects crossing out of `A` are stamped `owner = A` (Crossing Stamp). Calls into `/p/` (`Poly`) preserve `R_act` and only pass through caller-supplied `mut` refs. Escapable closures (`fn_esc`) run in `RO` with `ro`-projected captures. Scoped closures (`fn_scoped`) cannot outlive their creating `R_act` frame (Law B2 + non-escape checks).
2. **Scoped-Confinement Invariant:** No heap object, global, return value, defer record, or panic payload ever holds a `realm` or `fn_scoped` value — enforced syntactically on every escape site. The one exception is a literal deferred where it is written (`defer func() { ... }()`): it runs in its own frame's mode and may capture no `realm` or `fn_scoped` value.
3. **R3-Birth Invariant:** Every value of realm-pinned type `S_R` was allocated inside package `R` — enforced statically by banning external construction, copying, embedding, or defined-type wrapping of `S_R`.

### 8.2 Hazard Coverage Matrix

| Rule / Attack Vector | PR #6495 / #6207 Enforcement | Interrealm v3 Enforcement | Bucket |
| --- | --- | --- | --- |
| R1: Non-crossing write to realm global | Runtime `enterReadOnly` panic | Compile-time `RO` mode error | **A (Static)** |
| R1: `/p/` method mutating foreign realm object | Runtime `isReadonly` panic | Compile-time `ro` param rejection (Law B1); `0.9` code stays under the runtime rule | **A (Static)** |
| R2: Stored/returned/deferred writing callback | Runtime `lend.go` + `byValueReadOnly` | Compile-time `scoped` escape rejection | **A (Static)** |
| R2: Bound mutating method value escaping | Runtime `byValueReadOnly` / save refusal | Compile-time `scoped func` escape rejection | **A (Static)** |
| R2: Malicious `/p/` interface plugin | Runtime `directImports` heuristic | Compile-time Option A interfaces (`I` is read-only; `mut I` blocked by Law B1) + runtime `foreignLib` view-only check for unimported library objects | **A (Static) + Runtime backstop** |
| R3: Foreign struct literal / copy / `type Evil R.S` | Runtime `checkCopy`/`checkBirth` + partial lint | Compile-time Pass 1 + Pass 2 R3 check | **A (Static)** |
| R4: `cur` escape (return, closure, `&cur`, `[]any{cur}`) | Partial deploy check + runtime HIV/save check | Compile-time `scoped` + immutable + non-addressable | **A (Static)** |
| PR #6207 §5.1d: Confused-deputy argument write | Documentation warning only | Compile-time Law B1 + `any` cannot assert `mut *T` | **A (Static)** |
| PR #6207: Adopted `maketx run` function values | Known-open edge case | `fn_esc`/`xfn` typing + Crossing Stamp | **A (Static)** |
| Untyped container (`mut any`) mutable downcast | Implicit runtime ownership panic on write | Explicit `v.(mut *T)` ($O(1)$ type + owner check) | **B (Explicit Runtime)** |

**Preserved VM Semantics (Unchanged):** `cur.Sub(...)` sub-realm tokens, `recover()` boundaries (catches within `/p/`, stops at `cross`), and `AssertOriginCall` boundaries on cross-realm closures.

---

## 9. Comparison with Rust and Swift

| Dimension | Gno Interrealm v3 | Rust | Swift |
| --- | --- | --- | --- |
| **Mutability model** | Transitive `mut` on references; read-only by default (`ro(τ)`). **Shared mutable aliasing allowed** within the same realm. | Inherited mutability (`&T` / `&mut T`) + **aliasing XOR mutability**. | Value semantics by default (`struct` CoW), `let`/`var`, `inout`; reference types (`class`) lack transitive `const`. |
| **Lifetimes & escape** | **Binary (`scoped` vs. escapable)** — zero lifetime parameters (`'a`). | **First-class lifetimes (`'a`, `'b`)** + borrow checker + HRTBs. | **Non-escaping closures by default** (`@escaping` opt-in) + `~Escapable` / `~Copyable` (Swift 5.9–6.2). |
| **Isolation boundary** | **Coarse-grained per-realm ownership** (`RW`/`RO`/`Poly` + Laws B1/B2 + R3 + Crossing Stamp). | **Per-value affine ownership** (`Send`/`Sync` thread boundaries). | **Actor isolation** (`actor`, `Sendable`, `sending`). |
| **Checking cost & ergonomics** | Single-pass modular $O(N)$; no borrow-checker fighting; `Get`/`GetMut` pairing until generics arrive. | Zero runtime cost; steep borrow-checker learning curve. | Moderate migration friction (Swift 6 `Sendable` migration is analogous to Gno's `mut`/`scoped` migration). |

Interrealm v3 intentionally sits in the sweet spot between Swift's binary non-escaping closures and Rust's transitive mutability: because Gno is garbage-collected and single-threaded per transaction, dropping aliasing-XOR-mutability and lifetime parameters eliminates most of Rust's ergonomic friction while preserving static interrealm write soundness.

---

## 10. Implementation Architecture, Verification & Benchmarks

### 10.1 Code Map

| Component | Files |
| --- | --- |
| Contextual qualifier scanner (`mut`, `scoped`) | `gnovm/pkg/parser/qual.go`, `qual_test.go` |
| AST & Go-typechecker erasure | `gnovm/pkg/gnolang/nodes.go`, `go2gno.go`, `gotypecheck.go`, `gnovm/pkg/transpiler/transpiler.go` |
| Type representation & memoized predicates (`ro`, `Esc`, `R3`, `ContainsBoundaryMutType`) | `gnovm/pkg/gnolang/types.go`, `interrealm_types.go`, `interrealm_types_test.go` |
| Modular 2-pass static checker (Pass 1 Laws B1/B2/R3, Pass 2 body rules) | `gnovm/pkg/gnolang/interrealm_check.go`, `preprocess.go`, `interrealm_check_test.go` |
| Crossing Stamp (`Machine.crossOwners`) & Bucket B `v.(mut *T)` | `gnovm/pkg/gnolang/interrealm_runtime.go`, `machine.go`, `op_call.go`, `op_expressions.go` |
| Migrated reference libraries | `gnovm/stdlibs/strings/builder.gno`, `gnovm/stdlibs/bytes/buffer.gno`, `examples/gno.land/p/nt/avl/v0/{tree,node}.gno` |
| Differential Shadow-Assert oracle & migration/known-limit tests | `gnovm/pkg/gnolang/interrealm_shadow_test.go`, `interrealm_v3_migration_test.go` |
| Runtime machinery kept for 0.9 only | `interrealm_lend.go` and its tests, `Machine.lends` and `Frame.lendTok` run only for 0.9 packages |

### 10.2 Differential Oracle Verification

`TestInterrealmV3ShadowOracle` (`interrealm_shadow_test.go`) runs seeded multi-realm programs through both the Interrealm v3 static checker and the live GnoVM runtime:
- **60 seeds:** 33 statically accepted & executed cleanly (158 verified writes), 27 buggy programs statically rejected at compile time, **0 Bucket A runtime panics**.
- **Codec parity:** `TestCodecParity_Gnolang` passes 29/29 with zero `ObjectInfo` or Amino wire-format changes.

### 10.3 Benchmark Impact (`lend.go` skipped, Apple M5)

Measured with `go test -run='^$' -bench='BenchmarkOpCallWarm|BenchmarkLend' -benchmem -benchtime=200ms -count=1 ./gnovm/pkg/gnolang/`:

| Benchmark | PR #6495 (`lend.go`) | Interrealm v3 (Post-Cleanup) | Delta |
| --- | --- | --- | --- |
| `BenchmarkOpCallWarm` | `230.8 ns/op`, `89.18 ns/op(pure)`, `0 B/op`, `0 allocs/op` | `232.6 ns/op`, `86.66 ns/op(pure)`, `0 B/op`, `0 allocs/op` | `0 B/op`, `0 allocs/op` preserved |
| `BenchmarkLendLit1` | `1707 ns/call`, `933,730 B/op`, `10,096 allocs/op` | `1632 ns/call`, `866,441 B/op`, `7,096 allocs/op` | **-3,000 allocs/op (-29.7%)** |
| `BenchmarkLendLit4` | `5046 ns/call`, `3,602,202 B/op`, `33,100 allocs/op` | `5579 ns/call`, `3,393,624 B/op`, `25,100 allocs/op` | **-8,000 allocs/op (-24.2%)** |
| `BenchmarkLendCallback/k=1` | `2265 ns/call`, `110,194 B/op`, `1,113 allocs/op` | `1982 ns/call`, `104,075 B/op`, `813 allocs/op` | **-300 allocs/op (-27.0%)**, -12.5% ns/call |
| `BenchmarkLendNest/d=64` | `208639 ns/call`, `29,467,125 B/op`, `139,752 allocs/op` | `233672 ns/call`, `29,055,309 B/op`, `120,253 allocs/op` | **-19,499 allocs/op (-14.0%)** |
| `BenchmarkLendDrop/slice` | `1756 ns/call`, `949,165 B/op`, `11,111 allocs/op` | `2101 ns/call`, `883,817 B/op`, `8,111 allocs/op` | **-3,000 allocs/op (-27.0%)**, -35 gas/call |

---

## 11. Rollout, Migration & Future Work

1. **Staged Activation (`EnableInterrealmV3Check`):** Currently defaults to `false` so un-migrated packages continue to compile while `stdlibs/` and `examples/` adopt `mut` receivers and `scoped func` callbacks. Flipping `EnableInterrealmV3Check = true` activates full static enforcement chain-wide.
2. **Gas Metering for Crossing Stamp:** Before mainnet activation, meter `Machine.stampCrossingValues` per visited object/edge (mirroring `Copy` and `FinalizeRealmTransaction` gas accounting) so adversarial deep object graphs crossing boundaries cannot perform unmetered work.
3. **Generics & Shrinking Bucket B:** Once Gno supports type parameters (`avl.Tree[K, V]`), typed containers will return `mut *V` directly from `GetMut` without passing through `mut any`, eliminating `v.(mut *T)` from ordinary realm code and leaving Bucket B strictly for genuinely dynamic reflection/heterogeneous-map use cases.
