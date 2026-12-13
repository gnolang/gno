# PRxxxx: Initialization order through interface calls and recursive functions

## Context

gnolang/gno#6625 reports that package variable initialization "misses
dependencies through interface method calls":

```go
type I interface{ M() int }
type T struct{}
func (T) M() int { return j }
func f() int { return 42 }
var a = I(T{}).M()
var j = f()
```

A gc binary prints `42 42`, Gno prints `0 42`. In the pointer variant
(`var s = mk()` read through `s.n`) gc prints `7 7` and Gno panics with a nil
dereference. The issue asked for Gno to follow gc. This ADR records what gc
actually does, why Gno keeps its ordering for interface calls, and the
separate bug in the same code that the investigation found and this PR fixes.

## What gc does

The Go spec (Package initialization) counts as references only names and
method values or expressions `t.m` "where the (static) type of t is not an
interface". A call through an interface is not a reference.

- **go/types and types2** follow the spec. `Info.InitOrder` for the program
  above is `a = I(T{}).M()`, then `j = f()`. Since the unified IR, gc takes its
  initialization order from types2 (`cmd/compile/internal/noder/writer.go`,
  `pkgInitOrder`). gc's dependency analysis is therefore the spec's, and does
  not see through interfaces.
- **gc's static initialization** (`cmd/compile/internal/staticinit`) is what
  prints `42 42`. When an initializer can be evaluated at compile time, gc
  writes the value into the binary's data section, so it is set before any
  initializer runs. Two classes of initializer qualify:
  - Static expressions, in every build mode: constants (`var j = 42`),
    string literals, composite literals of static values
    (`[2]int{1, 2}`), and their addresses (`var s = &S{n: 7}`).
  - Inlined calls that reduce to such an expression (`var j = f()` with
    `func f() int { return 42 }`, `var s = mk()` returning `&S{n: 7}`), only
    when the inliner runs.
- Measured with go1.25.9 (types2 `InitOrder`, `go run`,
  `go run -gcflags=all='-N -l'`):

  | program | go/types order | gc | gc -N -l | Gno |
  |---|---|---|---|---|
  | issue, scalar (`j = f()`) | a, j | 42 42 | 0 42 | 0 42 |
  | issue, pointer (`s = mk()`) | a, s | 7 7 | nil deref | nil deref |
  | `j = f()`, f not foldable (side effect or loop) | a, j | 0 42 | 0 42 | 0 42 |
  | `B = 42` (var_initorder15) | A, B | 42 | 42 | 0 |
  | `s = &S{n: 7}`, `arr = [2]int{1, 2}`, `str = "abc"` | a, s, arr, str | 12 | 12 | nil deref |

  gc's answer depends on optimization flags, the inlining budget, and
  whether the initializer folds.
- Go maintainers treat a static-init result that differs from the spec's
  order as a compiler bug: golang/go#66585 ("this looks like
  cmd/compile/internal/staticinit not getting it right"; fixed by restricting
  the optimization), and golang/go#51913. A program can observe this behavior
  only by reading a later variable without referencing it, which in practice
  means through an interface.

## Decision

### 1. Keep the spec's order for interface calls

Gno does not add dependency edges for calls through interfaces. It matches
go/types, and every gc build whenever the later variable's initializer is not
emitted as static data. gc differs in two ways. Static expressions are
emitted as data in every build mode: this is deterministic, but it is a
code-generation property that the spec does not define, not dependency
analysis (see the gc-exact alternative). Inlined calls are emitted as data
only with the inliner on, and the result changes with compiler flags and
versions. Adding dependency edges would match neither: gc's early values come
from the data section, not from running the later initializer first (the
order of side effects shows this; see `var_initorder_iface3`). New filetests
(`var_initorder_iface1`–`11`) pin this behavior, each checked against
go/types, gc and gc -N -l. They are listed below. The misleading comments in
`var_initorder15/16`, which said gc "sees through the interface", are
corrected.

### 2. Fix dependencies lost through functions already being walked

`resolveEffectiveDeps` memoized each declaration's transitive variable
dependencies during a DFS. When the DFS met a function already on its path, it
skipped it, and it then cached the partial result of every declaration walked
below that point. A function is on the path again either through mutual
recursion, or simply because two initializers share it and the walk reached
the second initializer from inside the function. Two consequences followed,
both deterministic divergences from gc and go/types:

- A variable whose initializer entered mutual recursion at a different
  point could be initialized before what it reads (`var_initorder_recfn1/2`,
  gc `1 2 1 2`, Gno `1 0 1 2`). Order changes need mutual recursion.
- A cycle `v -> F -> ... -> v` was missed when the walk reached `v` from
  inside `F`, so Gno accepted a program that gc rejects as an initialization
  cycle. This needs no recursion: `var A = d(); var V = d()` with
  `func d() int { return V + 1 }` ran in the VM (`var_initorder_recfn3`,
  `var_initorder_sharedfn_cycle`). With recursion it could also run until the
  allocation limit (`var_initorder_recfn4`). On chain the go/types check
  rejects these programs first (see Consequences).

`resolveEffectiveDeps` plus the Kahn loop in `runFileDecls` are replaced by
`initializationOrder`:

- **Phase 1** is Tarjan's strongly-connected-components walk, in the old
  walk's order: roots in declaration order, deps sorted by name. Mutually
  recursive functions form one component. A variable met again on the walk's
  path panics exactly as before, so existing messages are unchanged. A
  component with a variable and more than one node is now also a cycle. It is
  reported with a deterministic chain (`v -> F -> G -> v`), the same chain
  gc reports.
- **Phase 2** is Kahn's algorithm over the components, with functions as
  pass-through nodes. A function component completes when all its deps have
  completed, and the variable with the lowest declaration index among the
  ready ones runs next. This is the same rule as before, but without
  building any function's transitive variable set.

## Alternatives considered

- **Conservative interface edges.** At a call or method value on interface
  `I`, add an edge to every same-package method that could implement it (by
  name, or by every type converted to `I`). We prototyped the by-name variant.
  It failed 10 of the 11 new iface filetests and the existing
  `var_initorder15/16`:
  - It reverses the order of observable side effects relative to every gc
    build (`var_initorder_iface3`).
  - It rejects valid Go as a "circular dependency" (`var_initorder_iface11`,
    which gc and go/types accept).

  With #6347, which runs a Tarjan cycle check over the same `ATTR_DECL_DEPS`
  graph, those false cycles would become preprocess errors. The edge count
  is also types × interfaces × call sites.
- **gc-exact: emulate static initialization.** Initialize "static"
  initializers before all others. Static expressions (constants, strings,
  composite literals of static values, `&T{...}` of those) are emitted as
  data by gc in every build mode, so this part could be matched
  deterministically. Inlined calls cannot. Emulating it means reproducing
  `cmd/compile/internal/staticinit`'s rules exactly (which expressions count,
  copies of other static variables, closures without captures), and pinning
  them in consensus while gc keeps changing them (golang/go#66585 narrowed
  them in 2024). It would match the issue's `var j = 42` but not its
  `var j = f()`. It adds a rule the spec does not have, which Go's
  maintainers treat as a source of bugs when observable, and it changes
  consensus. Rejected. The difference is documented for realm authors in
  `docs/resources/go-gno-compatibility.md` ("Package variable
  initialization").
- **Patch the memo only.** Keep per-function transitive sets and fix them
  with an SCC union. This worked (it was the first iteration of this PR), but
  Kahn over the components needs no per-function sets, and is simpler.

## Consequences

### Consensus and replay

Interface-call ordering is unchanged, so no deployed package changes on that
account.

Genesis, `addpkg` (`MsgAddPackage`) and `maketx run` (`MsgRun`, whose
ephemeral package `VMKeeper.Run` initializes with `RunMemPackage`) all go
through `initializationOrder`. All three first run `TypeCheckMemPackage`,
whose go/types pass rejects initialization cycles ("initialization cycle
for V"). That check also runs on genesis replay: `AlreadyOnChain` skips
admission rules only, not type errors. The newly reported cycles
(`var_initorder_recfn3/4`, `var_initorder_sharedfn_cycle`) are therefore
already rejected on chain before initialization starts. The runtime panic
is a second line behind the type check, for callers that skip it (e.g.
`gno run`). It cannot change a chain's result.

The one consensus change is the order fix. A package go/types accepts gets a
different initial state if, and only if, some variable's initializer reaches
mutually recursive functions and, through them, a variable that the old memo
dropped, declared so that the old order ran the dependent first
(`var_initorder_recfn1/2`, the txtar).

The order depends only on the preprocessed AST, not on execution. To check a
chain, run `initializationOrder` and the old `resolveEffectiveDeps` plus Kahn
side by side on every package in its genesis, `addpkg` and `run` history, and
compare the orders. For this PR they were compared on every package
initialized by `gno test ./...` over `examples/` (763 packages) and by the
gnovm filetests. They differed only on the new `var_initorder_recfn*` and
`var_initorder_sharedfn_cycle` filetests.

Migration and activation: ship in a release treated as a hard fork for
replay. Before activation, run the order comparison over the target chain's
history. With zero differences, no gating is needed. Otherwise, gate the new
order on a chain upgrade height so earlier blocks replay with the old order.

### Gas

Initialization ordering is not metered, before or after this change. The new
algorithm is O(V + E + V log V) in reachable declarations and dependency-name
edges, and both are bounded by the AST nodes that preprocessing already
walks. It allocates a map entry and a small struct per node and one slice
entry per edge. No gas constant changes. The interface decision adds no
work.

### Interaction with #6347

#6347 adds a preprocess-time Tarjan cycle check over `ATTR_DECL_DEPS`. This
PR adds no edges to that graph. #6347 does add one edge kind, a method on a
call result (`mk().M()`, which go/types counts as a reference and Gno
currently misses), which changes the runtime order too, not only the cycle
check; it composes with this walk unchanged. #6347's check catches the
`recfn3/4` and `sharedfn_cycle` cycles at preprocess, as the go/types check
already does on chain. When both land, the `// Error:` goldens of
`var_initorder_recfn3/4` and `var_initorder_sharedfn_cycle` take #6347's
preprocess wording, and the two Tarjan walks over the same graph could share
one implementation. The `var_initorder_iface11` filetest guards against a
future edge kind making #6347 reject valid Go.

## Key files

- `gnovm/pkg/gnolang/initorder.go`: `initializationOrder`, `sccCyclePath`,
  `panicCircularDep`.
- `gnovm/pkg/gnolang/machine.go`: `runFileDecls` runs the returned order.
- `gnovm/tests/files/var_initorder_iface{1..11}.gno`,
  `var_initorder_recfn{1..4}.gno`, `var_initorder_sharedfn_cycle.gno`.
- `gno.land/pkg/integration/testdata/addpkg_initorder_iface_recursion.txtar`.
- `docs/resources/go-gno-compatibility.md`: "Package variable initialization".
