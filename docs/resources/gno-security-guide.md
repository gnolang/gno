# Gno Security Guide for Realm Authors

This guide consolidates the practical security learnings from auditing
cross-realm attack vectors in the Gno VM. It is the long-form companion
to `gno-security.md` (which defines the numbered threat classes) and
assumes the vocabulary of `gno-interrealm.md` (realm-context,
realm-storage-context, the four rules, `cur realm`, `IsCurrent()`). For writes,
`gnovm/adr/pr6495_cross_to_write.md` is the decision record.

The goal: tell a realm author what they must do, and what they must
*not* do, to keep their realm's state safe from external manipulation.

---

## 1. Threat Model

A "victim" realm `/r/V` is one that holds state and exposes APIs.
An "attacker" is any actor — an end user, another realm `/r/A`, or a
pure package `/p/A` — that can call into `/r/V`'s exposed surface.
The attacker's goal is to mutate `/r/V`'s persisted state in ways
`/r/V` did not consent to (forge tokens, change ownership records,
silently flip a flag, etc.).

We assume the attacker:

- Can deploy their own `/r/A` or `/p/A` and import `/r/V`.
- Can call any exported function or method `/r/V` makes available.
- Can hold any pointer `/r/V` returns from its public API.
- Cannot use `reflect`, `unsafe`, goroutines, or any escape hatch
  outside the documented Gno surface (these do not exist in Gno).
- Cannot read `/r/V`'s unexported package-private fields (Go's
  package-scoped identifier rule applies in Gno too).

The threat is **write authority laundering**: causing a write to
`/r/V`-stamped data while `m.Realm` is `/r/V` and the writing code
path is attacker-controlled.

---

## 2. Four Structural Defenses

The single rule behind them: a realm's stored state changes only during a
crossing call into that realm. Inside it, the realm's own code and the library
code it names write as usual; code that arrived as a value from someone else
never acts for the realm, except a reference to the realm's own stored
functions (see [the four rules (R2b)](./gno-interrealm.md)).

The VM provides four independent defenses. A realm becomes
exploitable when an API design defeats all of them at once.

### 2.1 Entered Without Crossing Is Read-Only

An `/r/`-declared callable (function, method, closure) called while its
realm is not current runs read-only: it reads anything, constructs
objects owned by its realm, writes objects allocated during the current
read-only stretch, and writes no stored object, its own or the caller's.
The refusal reads `<realm>'s code was entered without crossing and is
read-only (call its crossing function)`.

Consequence: an attacker cannot get *their own code* to run with
victim's authority by tricking the victim into calling it, and cannot
write the victim's state through the victim's exported non-crossing
functions or methods. Writers are crossing functions.

### 2.2 Storage Site (library-owned receivers only)

A `/p/`-declared method invoked on a receiver owned by a `/p/` package runs as
the caller; after initialization that package's immutability check refuses a
write to its own state. A receiver owned by a realm is a view: the method's
writes to the owner's object are refused.

Consequence: library methods (`avl.Tree.Set`, `grc20` methods) write the
caller's own objects under the caller's authority. A realm's stored object is
not writable this way; the owner exposes a crossing function.

### 2.3 Function Values Write Only Where the Call Line Shows It

A plain function writes its realm's stored state only when called by name by
code that may already write, or as a callback lent for that one call. A plain
function is one without a `cur realm` parameter. So it writes only as the
realm's own code called by name or a local helper, as a literal written in
place as an argument while that call runs (lent to the realm's own function or
a `/p/` function called by name, never to another realm's function), or as a
literal called where it is written. Called by name means a direct call of a
`/p/` function or method, including a method called on an interface value that
holds a `/p/` type the realm trusts (§3 C), or a call through a local set once
to a declared function and only ever called; a method value is not. A
callback passed on down a chain of functions that only call it keeps its loan;
a function that stores it or hands it to something that keeps it ends it. A local helper used inside a
literal that is lent in place is refused: call it outside the literal, or write
its body in the literal. It gains no
authority by changing hands, whether by storage, passing, or a higher-order
method.

Consequence: a stored, returned or handed-over function value can write no
stored object; the same holds for a method value. An `/r/`-declared closure
called from another realm runs read-only (§2.1); a callback that must write its
own realm is a crossing closure (`func(cur realm) {...}`) called with `cross`.

### 2.4 Readonly Taint

Values read from a foreign realm carry an `N_Readonly` taint that
propagates through field access, indexing, slicing, interface
boxing/unboxing, and conversion. Any write attempt against a tainted
target panics with `cannot directly modify readonly tainted object`. A
struct or array value of another realm's declared type cannot be copied at
all (`cannot copy <type> outside realm <realm> (use a pointer)`); the type
checker refuses a declaration or copy first (`cannot hold a value of <T>
outside its realm (use a pointer)`), and a run-time allocation fails with
`cannot allocate <T> in realm <R>`. Hold a pointer instead.

The readonly check fires uniformly at every write path: `=`, `+=`,
`++`, `*p = v`, `s[i] = v`, `m[k] = v`, `delete(m, k)`,
`copy(dst, src)`, `append(s, v)` (when `s` is foreign-tainted), etc.
The Gno VM has no audited write path that skips this check.

---

## 3. The Safety Hypothesis

A victim realm `/r/V` is safe from external state mutation if **all
three** of the following hold:

### (A) All logic-data types are `/r/`-declared.

Define your data types (`type User struct {...}`, `type Order
struct {...}`) in your own `/r/V` package, not in a shared `/p/`.
Two reasons:

1. `/p/`-attacker code cannot reference `/r/V` types in its
   signatures (the import direction `/p/ → /r/` is forbidden). An
   attacker cannot declare `func (e Evil) Mutate(*v.User)` because
   `v.User` is unreachable to `/p/A`.
2. Any `/r/`-attacker impl of an interface taking `*v.User` runs
   read-only when `/r/V` calls it (§2.1), so its writes are refused.

### (B) No `/p/`-type embedded in `/r/V`-data has higher-order methods with concretely-`/p/`-typed callbacks.

The subtle one. If `/r/V` has

```go
type Wrapper struct {
    Inner *somelib.Node
}
```

then attackers reach `Inner` (it's exported), and `somelib.Node` may
have `Iterate(cb func(*Node) bool)` or `Apply(fn func(*Node))`.
`Apply`'s body runs under the caller's authority: the `*Node` is owned
by `/r/V`, not by a `/p/` package, so
V's node is a view. When the attacker calls `Apply` with a top-level
`/p/A.Evil` of signature `func(*somelib.Node)`, `Evil` inherits the
attacker's realm, and its write to V's node is refused with `cannot
modify object owned by another realm from library code (call a crossing
function of the owning realm)`. This family is closed by the view rule; the filetests
`zrealm_launder_rdata_embed_p.gno` and `zrealm_launder_rdata_ptrfield_p.gno`
pin the refusal.

Types that historically had this shape include
`nt/avl/v0/node.Iterate(cb func(*Node) bool)`,
`moul/cow/node.Iterate(cb func(*Node) bool)`,
`onbloc/json/builder.WriteObject(fn func(*NodeBuilder))`.

### (C) Victim does not invoke caller-supplied function/interface values while holding its own authority.

The mirror of (B), viewed from `/r/V`'s API surface. If `/r/V` has

```go
func ApplyHook(fn func(any)) {
    fn(internalState)
}
```

and an attacker passes a closure, the outcome depends on where it is
declared: an `/r/A`-declared closure runs read-only (§2.1), while a
`/p/` closure built under `/r/A` runs view-only when `/r/V` calls it
(§2.3). Either way the closure's writes into `/r/V` are
refused.

A top-level `/p/` function value (a `FuncDecl`, not a closure) is the
same: `fn(internalState)` calls a value, not a name in `/r/V`'s source,
so it runs view-only. Only a call that names the function
(`lib.Apply(internalState)`), or reads it from a `/p/` package-level
variable (`lib.Handlers[k] (internalState)`, fixed after init), acts for
`/r/V`; `/r/V`'s own callback reached through such a call keeps `/r/V`'s
authority.

An interface works the same way: `r.Run(internalState)` with a caller's `r`
runs view-only unless `/r/V`, or the package whose code makes the call,
imports `r`'s package directly; a standard-library package counts anywhere in
`/r/V`'s import tree. A trusted library's types may still be picked by a
caller. A method value, `f := r.Run; f(internalState)`, never
writes, also when its package is in `/r/V`'s import tree.

Empirically verified across 60+ probe filetests:
`gnovm/tests/files/zrealm_launder_rdata_*.gno`.

---

## 4. The Encapsulation Pattern (GRC20 Reference)

`gno.land/p/nt/grc20/v0` is the canonical example of *safe*
`/p/`-declared data. It violates (A) — `Token`, `PrivateLedger`, and
`fnTeller` are all `/p/`-declared — but compensates with airtight
encapsulation:

| Defense | How |
|---|---|
| All sensitive fields are unexported | `Token.ledger`, `PrivateLedger.balances`, `PrivateLedger.allowances`, `fnTeller.accountFn` all lowercase. Foreign packages cannot access them. |
| No exported method leaks an interior pointer | No `Token` method returns `*PrivateLedger`, `*avl.Tree`, or `*avl.Node`. |
| Authority transitions gated by `rlm.IsCurrent()` | Every `Teller` method checks `rlm.IsCurrent()` before resolving `rlm.Previous().Address()`. |
| A frame-relative teller never leaves its realm | `CallerTeller` hangs off `*PrivateLedger`, which `NewToken` gives only to the creating realm, so a foreign realm cannot mint one. Every write also checks that the invoking realm is the token's own `origRealm` (host compared after stripping any `realm.Sub` subpath), so a teller that is legally built and then *exported as a value* is inert elsewhere. Keying on the actor instead would miss two cases: a realm charged by a realm it calls, and `TransferFrom`, whose actor is the spender while the debited owner is a parameter. |
| Forgery defended by nominal type assertion | `IsCanonicalTeller(t)` checks `_, ok := t.(*fnTeller)`. Embedding wrappers (`type Evil struct { Teller }`) fail this check despite method promotion. |
| `*PrivateLedger`'s unauthenticated mutators isolated by package privacy | `Mint`/`Burn`/etc. have no `rlm` check. They're safe only because no realm exports the `*PrivateLedger` pointer. |

Realm authors using GRC20 must:

1. Store `*PrivateLedger` in a **lowercase** package-level variable.
2. Expose only authenticated entry points (`func Transfer(cur realm,
   to address, amount int64) { userTeller.Transfer(0, cur, to,
   amount) }`).
3. If accepting a `Teller` from external callers, gate with
   `IsCanonicalTeller(t)` before dispatching its methods.
4. Never import `gno.land/r/tests/vm/test20` (its `PrivateLedger` is
   deliberately exported for tests; using it in production = instant
   compromise).

---

## 5. Anti-Patterns and Footguns

### 5.1 Exposing a pointer to mutable state

```go
var users []*User
func Users() []*User { return users }   // attacker gets aliased slice
```

Any pointer (slice header, map, struct pointer) returned by a getter
is mutation-attempt surface. The readonly taint protects you from
direct field writes (`Users()[0].Name = "x"` panics). A `/p/` method
called on a reference that left your realm runs with the *caller's*
authority, not yours: a realm-owned receiver is a view, so its write to your
stored object is refused with
`cannot modify object owned by another realm from library code
(call a crossing function of the owning realm)`.

```go
var users = avl.NewTree()

func Users() *avl.Tree                   { return users }        // view: Set() is refused
func SetUser(cur realm, k string, v any) { users.Set(k, v) }     // the owner's crossing function
func ReadUsers() *rotree.ReadOnlyTree    { return rotree.Wrap(users, nil) }
```

**Rule**: a reference that leaves your realm is a view. To let another
realm write, expose a crossing function that names your own variable
(`SetUser` above); the caller calls that, and only your code performs
the write. A closure declared in your realm runs read-only when
another realm calls it; a crossing closure you hand out is a writer
anyone holding it can call with `cross`. A method value (`view.Set`) never writes, wherever it runs (§7.1). Fresh-object corner: a `/p/` object your
function builds and returns carries your realm's stamp from allocation,
so the caller cannot write it either.

#### 5.1a `/p/`-type with unexported fields but exported mutation methods

`avl.Tree` is the canonical example. All fields (`root`, `size`) are
unexported — a naive reviewer sees no exposed state — but `Tree.Set`,
`Tree.Remove` and `Tree.ReverseIterate` mutate or traverse the tree. A
getter returning `*avl.Tree` still publishes those operations to every
caller. The VM refuses a foreign caller's write to your stored tree, but
the getter is a read exposure and a later change to the type's method
set widens it. Keep the pointer unexported and expose only the reads you
mean to publish.

#### 5.1b Exported pointer fields on `/p/` structs

The same exposure exists one level of indirection deeper. If a `/p/`
struct has an exported field that is itself a pointer type whose type
has mutation methods, returning a pointer to the containing struct gives
every caller indirect access to those methods.

```go
// p/mylib
type Container struct {
    Items *avl.Tree   // exported pointer field — mutation methods reachable
    Label string
}

// r/V
var c = &Container{Items: avl.NewTree()}
func GetContainer() *Container { return c }
```

**Rule**: treat every exported pointer field of a `/p/` type as part of
the API you publish. The VM refuses a foreign write to your stored
object, but the field still exposes the type's method set to every
caller.

#### 5.1c A type's methods that write their arguments

A `/p/` method runs with the authority of whoever calls it, so a method
that writes one of its *arguments* (`h.CopyInto(dst)`) writes whatever
object that caller has authority over. When your own code calls a
library method with two of your objects, the method can write the one
you did not mean to expose. Name the object explicitly and read the
method set of any type you pass your own state into.

#### 5.1d Acting on a reference a caller passed in

A caller can pass your realm's own object back to you. Inside your
function the running realm is yours, so anything you do to that argument
you do to your own state:

```go
func Touch(cur realm, t *avl.Tree) { t.Set("k", "v") } // writes whichever of your trees the caller picked
```

**Rule**: never write through a reference received as an argument; name
the realm's own variable instead (`users.Set(k, "v")`).

### 5.2 Embedding a `/p/`-type with concrete-callback higher-order methods

The (B)-class vector. Even if your container is `/r/`-declared, if
its embedded `/p/`-type has `Apply(fn func(*T))` or `Iterate(cb
func(*Node) bool)`, attackers can launder via top-level `/p/`-fn
callbacks.

**Rule**: when embedding/fielding a `/p/`-type, audit its method set.
If it has any `func(...) func(*PType)`-shaped method, treat embedding
as **publishing a mutator API** to the world. Either don't embed, or
keep the field unexported AND don't return aliased pointers to it.

### 5.3 Accepting an attacker callback under your own authority

```go
func (v *MyService) ApplyHook(fn func()) {
    // fn runs view-only (library code) or read-only (another
    // realm's code), so it writes no stored object; it still reads
    // /r/V's state and can panic to abort the call.
    fn()
}
```

The (C)-class vector. The VM refuses the callback's writes, but it
still runs inside your call and can make it fail or read what you hand it.

**Rule**: do not build APIs around caller-supplied function or
interface values. Either:
- Type the callback parameter with one of your own `/r/V`-declared
  types so attackers can't supply a matching `/p/`-callback, OR
- Do not invoke caller callbacks at all; design synchronous APIs.

### 5.4 Trusting an interface value without canonical-type check

```go
func DoBanking(t grc20.Teller) {
    t.Transfer(0, cur, addr, amount)   // who is t? could be Evil{Teller}
}
```

Embedding an interface gives method promotion; a forged
`type Evil struct { grc20.Teller }` passes any seal/marker check via
the embedded methods.

**Rule**: at every public entry point that accepts an interface
implementer from external callers, gate with a canonical-type assert:

```go
if _, ok := t.(*grc20.fnTeller); !ok {
    panic("not a canonical Teller")
}
```

Or use the package-provided predicate (`grc20.IsCanonicalTeller(t)`).

The "unexported marker method" seal pattern is **bypassable via
embedding** — see
`examples/gno.land/p/test/seal/filetests/z_seal_*_filetest.gno` for
four working bypass tests. Sealing remains useful as documentation but
not as an enforced boundary.

### 5.5 `IsUser()` for payment guards

When accepting native coin payment via `unsafe.OriginSend()`, the
caller guard must be `cur.Previous().IsUserCall()`, **not**
`IsUser()`. `IsUser()` accepts `MsgRun` ephemeral realms, which can
consume the origin-send envelope before calling your function,
bypassing your payment check.

**Rule**: For payment-guarded entry points: `IsUserCall()`. See
[effective-gno.md § Verifying inbound Coin payments](./effective-gno.md#verifying-inbound-coin-payments).

### 5.6 `cur` skipped for caller identity

```go
func DoThing(addr address) {
    log[addr] = ...   // anyone can call this with any address
}
```

The `address` parameter is attacker-controlled. To identify the
actual calling realm, the function must take `cur realm` and derive
the address inside:

```go
func DoThing(cur realm) {
    addr := cur.Previous().Address()
    log[addr] = ...
}
```

This is class **2 (designation-forgery)** from `gno-security.md`.

The VM enters a crossing function or method only with a `cur` that is current,
so `cur.IsCurrent()` there is always true and proves nothing (see
[`gnovm/tests/files/zrealm_cur_method_backstop.gno`](../../gnovm/tests/files/zrealm_cur_method_backstop.gno)).
The check is required on any *other* realm value a function receives, such as
a secondary `rlm realm` parameter.

### 5.7 Stored `realm`-typed values

Storing a `realm` value (whether `cur` or `cur.Previous()`) into a
struct field, map value, package-level variable, or closure capture
panics at attachment time or transaction finalize:
`cannot persist realm value: realm values are ephemeral and tied to
a call frame`.
A function literal whose result type holds a realm value is refused when
the package is deployed: `a function literal's result cannot hold a realm
value`.

**Rule**: if you need to remember a caller across transactions, store
the `Address()` or `PkgPath()` (plain strings), not the realm value.

### 5.8 `unsafe.PreviousRealm()` alongside a `cur realm` parameter

`chain/runtime/unsafe.PreviousRealm()` is the pre-`cur realm` API for
obtaining the previous realm. Using it in a crossing function that already
receives `cur realm` is always wrong: it walks the frame stack and answers
from wherever it is called, while `cur.Previous()` names the realm that was
current when `cur` was minted.

```go
// WRONG: cur is accepted but never used
import "chain/runtime/unsafe"

func Set(cur realm, key, value string) {
    caller := unsafe.PreviousRealm().Address()  // ignores the cur token
    ...
}

// RIGHT
func Set(cur realm, key, value string) {
    caller := cur.Previous().Address()
    ...
}
```

Any import of `chain/runtime/unsafe` in a realm that also declares
crossing functions (`func F(cur realm, ...)`) is a red flag. The
`unsafe` package is appropriate only in non-crossing helpers that
make no authorization decision with it, or in realms that have not
yet been migrated to the `cur realm` API.

**Rule**: in crossing functions and methods, derive caller identity
from `cur.Previous()`, with no `cur.IsCurrent()` guard. Delete the
`chain/runtime/unsafe` import.

### 5.9 `OriginCaller()` as authorization identity

`unsafe.OriginCaller()` names the transaction origin, not necessarily the
immediate realm that crossed into your function. If a realm uses it as
an admin or ownership check, an intermediate realm can become a confused
deputy path unless the API is intentionally EOA-only and documents that
constraint.

```go
import "chain/runtime/unsafe"

func SetPaused(cur realm, next bool) {
    if unsafe.OriginCaller() != owner {
        panic("owner only")
    }
    paused = next
}
```

Prefer authenticating the realm that crossed into this frame:

```go
func SetPaused(cur realm, next bool) {
    if cur.Previous().Address() != owner {
        panic("owner only")
    }
    paused = next
}
```

Choose the caller identity primitive that matches the boundary you are
protecting:

| Context | Prefer | Why |
|---------|--------|-----|
| Realm API authorization | `cur.Previous()` | Authorizes the realm that crossed into this frame. |
| Payment-gated user action | `cur.Previous().IsUserCall()` plus the payment check | Rejects realm-mediated calls when the product requires a direct user call. |
| Explicit EOA-origin policy | `unsafe.OriginCaller()` | Only when the API intentionally follows the transaction signer through intermediate realms. Document this. |
| Remembering a caller for later | `cur.Previous().Address()` or `.PkgPath()` | Realm values are frame-local and must not be persisted. |
| Caller-supplied address parameter | Avoid for auth; derive inside the function | A parameter is only data supplied by the caller. |

**Rule**: use `cur.Previous()` for ordinary realm API authorization. Use
direct-user and origin-caller checks only when that is the actual product
policy, and make the tradeoff explicit.

### 5.10 Raw public text in `Render`

`Render(path string) string` is a public display surface. The `path`
argument and any user-authored state are attacker-controlled text. Do
not concatenate them directly into markdown links, tables, headings, or
HTML-like text.

```go
func Render(path string) string {
    return "# Echo\n\n" + path // raw markdown injection surface
}
```

Escape user text before display, or keep it in a format where the renderer
treats it as plain text. Prefer the official Gno markdown sanitizer for your
target Gno version over open-coded replacers.

```go
import "gno.land/p/nt/markdown/sanitize/v0"

func Render(path string) string {
    return "# Echo\n\n" + sanitize.InlineText(path)
}
```

This is not a cross-realm authority bug by itself, but it is a common
way to turn harmless stored text or URL path data into misleading UI.
Opinionated rendering libraries and frameworks can help keep this consistent,
but check whether each helper sanitizes internally or expects sanitized input.
See [Community Packages](./community-packages.md) for non-official markdown
builders and their review checklist.

---

## 6. Properties That Make the Boundary Stronger Than Expected

Two empirically-verified properties that strengthen the security
model beyond naive expectations:

### 6.1 Cross-realm panic aborts the transaction

A panic raised across a crossing call **cannot be caught by `recover()` in any
other realm**; a read-only or view-only frame is no crossing and writes nothing
stored, so its panics are recoverable. `PopFrameAndReturn` walks up frames
through `PopUntilLastReviveFrame` (`op_call.go:530`); a regular
`defer { recover() }` does not stop the unwind. The transaction
aborts entirely.

This means a write that *would* have panicked at the readonly check
takes the entire transaction with it. There is no half-mutated state
to clean up. Attackers cannot recover and retry under a different
guise.

(The `revive(fn)` builtin can catch cross-realm panics in test
contexts; this is the documented exception.)

### 6.2 Readonly taint sticks to a view

A struct value of another realm's declared type cannot be copied at all. A
pointer view keeps the `N_Readonly` bit through field access, indexing and
interface boxing, so a write through it panics. Reading a foreign value into a
local copy is refused before the copy exists.

---

## 7. Properties That Surprised Us (Worth Knowing)

### 7.1 Bound method values never write

`mv := victim.Apply` (bound method value) is a function value that remembers
its receiver; called by value, it never writes, also when its package is in
the calling realm's import tree: it can write no realm's stored objects,
neither the receiver nor an argument. Only a method called directly or
through an interface is trusted by its package (R2c, which for an interface
call asks for a direct import).
A method value an attacker binds on your view is refused wherever it runs. A
plain function value writes only as a local helper, as a literal lent in place
to the realm's own function or a library function called by name, or as a
literal called where it is written; stored, returned or handed to another
realm, it runs read-only. To keep a writer, store a crossing function and call
it with `cross`.

Method *expressions* (unbound: `(*T).Apply`) do not carry the
receiver stamp. Calling `me(recv, args)` and `recv.Apply(args)`
go through different paths.

**Implication**: returning `view.Set` for a `/p/`-type in your state hands out
no write: the object is yours, so a foreign caller's write is refused. To hand
out a writer, expose a crossing function
(`func Set(cur realm, k string, v any) { view.Set(k, v) }`); the caller
calls that, and only your code writes. To write your own object from
inside another realm's code, pass a crossing closure
(`func(cur realm, k string, v any) { mine.Set(k, v) }`) that the other
realm calls with `cross`. A plain closure declared in your realm, or a
method value of a method your realm declares, runs read-only there.

### 7.2 Conversion-time panic is recoverable inside a call

A refused conversion, Case 1 (foreign-readonly source) or Case 2
(foreign `/r/`-declared target), explicit `T(x)` or implicit, panics
with `m.PanicString`, like the write-time readonly check. A
`defer { recover() }` in the converting realm catches it, and the
refused conversion has written nothing. Only a refusal in a
package-level `var` initializer, with no call on the stack, is one
nothing recovers, and the transaction aborts.

### 7.3 Storage-construction-time check (Phase 2)

Allocating a foreign `/r/`-declared type with a composite literal,
`new()`, or `make()` panics:
`cannot allocate <type> in realm <m.Realm>`. Attackers cannot
populate impostor `*v.User` instances and pass them to victim
APIs that expect a user pointer. Construction must go through
constructors declared in the type's home realm (which allocate under
that realm even when entered without crossing). Converting to such a type,
directly or through one pointer level like `(*v.User)(&Fake{...})`,
panics with `illegal conversion to external realm type` (nil
pointers excepted, as are types whose underlying type is a
primitive, func, or chan type).

**Implication**: holding a realm-typed value, or a pointer to one, is
not authority. The type checker refuses `var u v.User` outside its realm.
A pointer that matches one in state you own proves only where it came from,
not who is calling. A non-nil `*v.User` can come from any API of `v` that
returns one, so `if u == nil { deny }` does not tell you who is calling. Authenticate the caller through `cur.Previous()`.

---

## 8. Verification Checklist for Realm Authors

Before deploying a realm:

- [ ] All my logic-data types are declared in this package (`/r/V`),
  not in a shared `/p/`. If using `/p/`-declared types
  (e.g. `grc20.Token`), they're stored in **unexported** package vars.

- [ ] Every exported function/method I expose does one of:
  - Pure read (returns primitives or values, no internal pointers).
    Non-crossing functions and methods are read-only for other callers.
  - Is crossing (`cur realm`) and authenticates via `cur.Previous()`;
    any secondary `rlm realm` parameter is checked with
    `rlm.IsCurrent()` first. The first `cur` needs no check, because
    the VM enters the function only with a `cur` that is current.
  - Documented intentionally permissive (faucet, public mint).

- [ ] No exported var or function returns a pointer aliasing
  internal mutable state. `grep -E 'func [A-Z].*\*' | grep -v error`
  on my package files is a useful sanity check.

- [ ] Every interface parameter from external callers is gated with
  a canonical-type assert (`IsCanonicalX(t)` or `t.(*ConcreteImpl)`)
  before invoking methods on it.

- [ ] No method I expose takes a `func(*MyPType)` callback (where
  `MyPType` is `/p/`-declared) and invokes it from within. If yes,
  retype the callback to use my own `/r/V`-typed parameter.

- [ ] No exported field is a `/p/`-pointer or embedded `/p/`-type
  whose type has `Iterate(cb func(*T))` / `Apply(fn func(*T))` /
  similar concretely-typed callback methods.

- [ ] No function writes through a reference it received as an
  argument; every write names my own variable (see §5.1d).

- [ ] No function treats a non-nil pointer to one of my types as
  proof of authorization (see §7.3).

- [ ] Payment-guarded entry points use `cur.Previous().IsUserCall()`,
  not `IsUser()`.

- [ ] Authorization checks do not use `unsafe.OriginCaller()` unless the
  function is intentionally EOA-origin-only and documents why immediate
  caller identity is not required.

- [ ] No `realm`-typed value is stored in package state, struct
  fields, maps, slices, or closure captures.

- [ ] Every closure, bound method value, or declared function I hand out
  carries no write power for another realm; writers are crossing functions or
  crossing closures, called with `cross`.

- [ ] My crossing functions never call a function value found in a slice, map,
  pointer or object a caller passed in.

- [ ] A method value of a `/p/` type bound on my object writes nothing,
  wherever it runs (see [the four rules (R2a)](./gno-interrealm.md)); my
  crossing function performs the write.

- [ ] Errors I return to other realms are pointer errors (`*MyError`), never
  struct values.

- [ ] A callback a caller hands me runs read-only for my state; I do not rely
  on it to write, and I check what it returns.

- [ ] A registry of crossing functions stores `func(cur realm, ...)` values
  and calls them with `cross`, so each writer acts for its own realm.

- [ ] `Render(path)` and any markdown helper output escape
  user-controlled path, profile, title, description, or message text
  before returning it, using the official Gno markdown sanitizer where
  practical.

- [ ] I have not imported `gno.land/r/tests/vm/test20` (deliberately
  insecure test fixture).

---

## 9. Worked Example: A Secure Counter Realm

```go
// gno.land/r/example/counter
package counter

import "chain"

// /r/-declared data type. (A) satisfied.
type Counter struct {
    value int
    owner address
}

// gCounter is unexported. The only way to reach it is through
// the methods exposed below.
var gCounter *Counter

func init() {
    // m.Realm = /r/example/counter during init; allocation
    // stamps PkgID = /r/example/counter.
    gCounter = &Counter{value: 0, owner: address("")}
}

// Public read. Returns a value, not a pointer.
func Value() int {
    return gCounter.value
}

// Public mutator: crossing, so it may write the realm's state. Its cur
// is minted per frame by the runtime, so it needs no IsCurrent() check.
func Increment(cur realm) {
    gCounter.value++
}

// Owner-gated mutator, authenticated by cur.Previous().
func SetOwner(cur realm, newOwner address) {
    if gCounter.owner != "" && cur.Previous().Address() != gCounter.owner {
        panic("not the owner")
    }
    gCounter.owner = newOwner
}

// NO method like:
//   func ApplyHook(fn func(*Counter)) { fn(gCounter) }
// because that violates (C).

// NO method like:
//   func GetCounter() *Counter { return gCounter }
// because that exposes an aliased pointer. The VM refuses foreign
// writes through it, but it publishes the type's whole method set.
```

This realm passes the checklist. Attackers can:

- Read `Value()` — returns a copy of the int (no taint, no harm).
- Call `Increment(cross(cur))` — crosses into `/r/example/counter`;
  bumps the value. This is the intended public API.
- Call `SetOwner(cross(cur), ...)` — gated by ownership check.

Attackers cannot:

- Write `gCounter.value` directly (unexported field).
- Get `gCounter` and Apply-launder it (no Apply method, no exported
  pointer).
- Forge a `cur realm`. The VM enters `Increment` and `SetOwner` only
  with a `cur` that is current, so an `IsCurrent()` check inside them
  would be true by construction (5.6). The forge is refused before the
  callee runs: a non-crossing `Increment(cur)` from another realm
  panics with `cannot cur-call to external realm function`, and on the
  only other route, `Increment(cross(cur))`, `cross` rejects a stale or
  forwarded token.
- Spoof `cur.Previous().Address()` (it's the live crossing frame).

---

## 10. Further Reading

- `gno-security.md` — numbered threat-class taxonomy (Class 1a/1b/2/3/4).
- `gno-interrealm.md` — the four rules, with the exact refusal for each.
- `gno-interrealm-v2.md` — updated specification reflecting current HEAD.
- `effective-gno.md` — pattern-level guidance including payment guards.
- `gnovm/tests/files/zrealm_launder_*.gno` — exploit-attempt filetest
  corpus referenced throughout this guide. Each test is annotated
  with the attack mechanism and why it succeeds or fails.
- [`misc/audit-pattern-harness`](../../misc/audit-pattern-harness/README.md) —
  audit pattern harness fixtures, expected records, and run instructions that
  keep recurring audit lessons executable.
- `examples/quarantined/gno.land/p/test/seal/filetests/z_seal_*_filetest.gno`:
  the four bypass tests demonstrating why seal is documentation, not
  defense.
