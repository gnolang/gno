# Typed constant overflow during preprocessing

## Context

Issue [#6392](https://github.com/gnolang/gno/issues/6392): a typed integer
constant expression that does not fit its type is a compile error in Go, and
`gno lint` / `gno test` already reject it through `go/types`. `gno run` and
any other path that skips `go/types` do not. The preprocessor folds the
expression by running it on a machine in `StagePre`, and the typed arms of
`+`, `-`, `*`, `/`, and unary `-` are the runtime operators. Those wrap.
`const c int8 = 100; println(c * 2)` therefore prints `-56` instead of
failing with `constant 200 overflows int8`.

Shifts are the one operator that checks the folded value, in
`shlCheckOverflow` / `shrCheckOverflow`, and only against the type's maximum.
`const a int8 = -1; println(a << 8)` is the constant `-256`, which overflows
`int8`, but the upper-bound check does not fire and the machine stores `0`.
The same shape with `rune` (`int32` in Gno's universe) prints `0` for
`-1 << 32`.

A non-constant expression is different on purpose. `var a, b uint64 = 8, 40;
println(a - b)` wraps in Go and must keep wrapping here. The differential
fuzzer's lint-run bucket (draft [gnolang/gno#6539](https://github.com/gnolang/gno/pull/6539),
corpus `misc/gnodiff/corpus/const/unsigned_sub.src`) is the constant form of
that subtraction: `go/types` and `gno lint` reject `uint64(8) - uint64(40)`,
and the VM used to evaluate it.

Untyped integer constants already fold through `big.Int` in the machine.
This change does not touch that path. Conversion diagnostics
(`constant N overflows IntKind`, `bigint overflows target kind`) stay as
they are: `ConvertTo` is a different path, and gc's wording there depends
on the conversion (`constant 200 overflows int8`, `cannot convert 1e3`,
`cannot use 1 << 64`). Rewriting those messages is a separate change.

A typed float constant that overflows (`const f float32 = 3.4e38; f * 10`)
used to fold to `+Inf`. gc rejects it. The same pre-check now rejects a
typed `float32` or `float64` `+`, `-`, `*`, or `/` whose result is an
infinity, with gc's wording. An in-range float still folds on the machine,
so its value and gas do not change. Untyped floats are unchanged.

Untyped rune constants ([#6389](https://github.com/gnolang/gno/issues/6389),
[#6390](https://github.com/gnolang/gno/pull/6390)) are out of scope.
`const_untyped_rune_mul.gno` and `const_untyped_rune_shl.gno` record the
current behavior so a later fix flips them on purpose.

## Decision

Immediately before `evalConst`, if every operand is a constant and the
result type is a typed integer, fold `+`, `-`, `*`, `/`, `<<`, `>>`, and
unary `-` with `math/big` and test the mathematical result against the
type's range. A typed float uses the same hook for `+`, `-`, `*`, and `/`,
at 512 bits, and rejects a result that rounds to an infinity.

- When the result does not fit, preprocessing panics with gc's wording:
  `expr (constant N of type T) overflows U` for a basic type, and
  `expr (constant N of U type Name) overflows U` for a defined type. `N` is
  the exact value, not the wrapped one. `U` is the underlying type. The
  shift check runs before the preprocessor rewrites the count to
  `uint(...)`, so the message names the source expression, and the panic is
  on the original node so the span is that expression.
- When the result fits, the machine still folds the expression. For a value
  inside the type's range the two's-complement operators, truncating
  division, and Go's own shift (which saturates at the width) produce the
  same bits. An exhaustive check of every `int8` and `uint8` pair locks
  that equality in, and a fuzz seed covers the `int64` and `uint64` edges.
  Leaving that path in place keeps preprocess gas on the meter `evalConst`
  already charges.
- The `math/big` work is not on that meter. It uses the Go heap, not the
  VM allocator, and it is bounded: an integer operand is at most 64 bits,
  a shift count is at most 1074, and a float operation is two values of
  the type at 512 bits. `int` and `uint` are hardcoded as 64 bits
  (`nocompile_on_32bits.go` already refuses a 32-bit host), so the range
  does not follow `GOARCH`.
- Shift counts above 1074, the bound `go/types` uses, are not typed
  overflows. They stay on the existing invalid-shift / `constant overflows`
  path. Division by zero stays on `AssertCompatible`.
- `%`, bitwise operators, comparisons, and untyped integers are unchanged.
  Bitwise results and remainders of in-range values stay in range, so they
  cannot hide a typed overflow. Untyped floats are unchanged. A typed
  float division by zero stays on the existing diagnostic.

`byte` and `rune` are not distinct types in the VM. The universe binds them
to `uint8` and `int32`, so a VM diagnostic says `uint8` or `int32` where gc
says `byte` or `rune`. A defined type does match gc (`of int8 type MyInt`).
The `go/types` diagnostic in a filetest is unchanged.

## Alternatives

Folding every typed integer constant in `big.Int` and skipping the machine
would make the stored value explicit, and would also drop the preprocess gas
those expressions charge today. A gas change can decide whether a
transaction succeeds. The check only replaces the machine when the result is
not representable, which `go/types` already rejects, so accepted packages
keep their values and their gas.

Putting the range check inside `addAssign` and the other typed arms would
see the wrapped result rather than the expression text, and would apply to
every `StagePre` evaluation, not only constant expressions.

Changing `ConvertTo` to gc's type names would rewrite the existing
conversion filetests without fixing the arithmetic bug. Conversion overflow
already panics; those messages stay as they are. The wording is not one
string: integer conversions, float-to-integer conversions, and values that
do not fit `int64` each say something different, and several of the panic
sites are shared with non-constant conversions.

[gnolang/gno#6409](https://github.com/gnolang/gno/pull/6409) also fixes #6392,
and it adds a file at this same path, `gnovm/pkg/gnolang/constfold.go`.
That PR folds every constant through a metered fork of `go/constant`,
including untyped runes and floats, and the result replaces the machine
fold. This check is the small version that can land first and be deleted
when that one lands. Renaming this file would not make the merge
mechanical: #6409's `constfold.go` is a different API (`foldConst`), and it
edits the same three `evalConst` sites in `preprocess.go`. The name stays.

## Consequences

- `gno run` of a typed integer constant that does not fit is now a
  preprocess error, matching `gno lint` and gc for `int`, `int8`..`int64`,
  and `uint`..`uint64`. A typed `float32` or `float64` constant whose
  result is an infinity is the same kind of error (`f * 10 (constant
  3.4e+39 of type float32) overflows float32`).
- In-range typed constants, untyped constants, and non-constant arithmetic
  are unchanged, including wraparound of runtime subtraction,
  multiplication, and negation of the most negative value, and including
  the bits and gas of an in-range float.
- `overflow6.gno`..`overflow14.gno` already rejected an out-of-range typed
  shift. They now name the value and the type, and the span is the
  expression rather than the enclosing function.
- A later run of the differential fuzzer should move
  `uint64(8) - uint64(40)` out of the lint-run bucket. `byte` and `rune`
  will still differ from gc by those two names.
