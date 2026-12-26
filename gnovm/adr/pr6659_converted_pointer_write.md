# ADR: Convert a value written through a converted pointer

## Context

Gno stores a value's type on the value, and an assignment copies both. Go allows
converting a pointer when the two element types have the same underlying type:

```go
var a address
p := (*Evil)(&a)
*p = Evil("x")
```

The write put `Evil` into `a`, a variable declared `address`, and every later
method call on `a` ran `Evil`'s methods. Code in another realm that takes an
`address` then ran the caller's `String` and `IsValid`.

Preprocess can't help, since `*p` and the value both have type `Evil`; only the
variable knows it is an `address`.

## Decision

Before a write whose target is `*p`, compare p's element type with the type of
the variable it points at (`slotConversionFor`). If they differ, convert the value
to the variable's type with `convertValue`, then assign as before. This covers
`=` with one or several values, and the key and value of a `range` assignment
over a list, string or map. String ranges now use `assignRangeIteration`, as the
other ranges do.

Only `*p` needs it. `p.F` and `p[i]` name a field or an element, whose type is
part of the shared underlying type. `*p += x` and `(*p)++` keep the variable's
type already.

A pointer to a byte of a byte-backed array needs nothing: such a write stores the
byte and no type.

A pointer to an interface type is left alone: an interface variable takes the
type of what it holds.

### Variables that held another type

The check trusts the type stored in the variable, and the write now keeps that
type, where it used to replace it. Two assignments stored another type than the
variable's own, so they are fixed too.

**Named bools.** With `type Flag bool`, a comparison assigned, returned, passed or
put in a literal as a `Flag` was converted to `bool`, so `f = n == 1` left a plain
`bool` in `f`. `checkOrConvertType` now converts a comparison to the type it is
assigned to, and to `bool` when there is none or it is not a bool type, such as an
interface.

A comparison joined by `&&` or `||` to anything but an untyped constant stays a
`bool`. Converting it there would change the type of `n == 1 && f`, and preprocess
would refuse `n == 1 && f || n == 1 && m == 2`, which it accepts today. A node
preprocesses every stored package when it starts, so one deployed package with such
a line would stop it from booting. `==`, `!=` and a switch case don't pass on the
type of their operands, so there the comparison does take the type of the other
side, or `bool` if that side is untyped.

**Ranges in a function literal.** `for k, v = range x` converts to the types of `k`
and `v`, which preprocess records on their nodes. In a function literal,
`codaPackageSelectors` replaces the node of a package variable, and it dropped the
record. The variable took the type of `x`'s elements, without the checks of a
conversion. The new node now keeps the record.

### Why a conversion and not only restoring the type

Writing a `T1` into a `T2` is `T2(x)`. Restoring the type without the checks of
`T2(x)` would leave open what those checks close. A slice another realm stores,
written through a `*[]byte` into a variable of a `/p/` type with a mutator, takes
that type, and the mutator writes the other realm's state. It could also build a
value of another realm's type. `convertValue` refuses both, and allows what it
allows for `T2(x)`.

`convertValue` asks whether the running realm may convert the value. With a write,
the realm that runs it and the realm that owns the variable can differ: a realm
that copies its stored slice to a `*[]byte` it was handed may convert that slice,
but the caller's variable is what receives the mutator. So `convertForSlot` also
refuses a value stored in, or made by, a realm other than the variable's owner. On
chain every variable has an owner. A variable of an external `_test` package has
none, and counts as another realm's.

**Merge order:** this relies on the variable's owner staying the realm that
converted the pointer. The change for reads through a converted pointer
(`pr6659_converted_pointer_read.md`) ensures that, with Case 1b of `convertValue` and with
`assertNotRetyped` when a realm stores the variable. It must be merged before this
one or together with it.

### Order of the checks

A `*p` the running realm may not write is reported before a refused conversion. So
a single write that needs a conversion takes the loop that several values take. A
range converts first, so a refused conversion writes neither the key nor the value.

## Alternatives

- Restoring the variable's type after `Assign2`. Refused for the reason above.
- Checking in `PointerValue.Assign2`. It doesn't know p's element type, so it
  can't tell an interface variable from a concrete one, and it runs on every
  write.
- Skipping the conversion when the variable holds a plain `bool`, and leaving
  comparisons alone. A variable declared `bool` could then still be given another
  type, which shows once it is stored in an interface.
- Refusing pointer conversions between declared types. Go allows them, and
  deployed code may use them.

## Consequences

- Consensus-affecting: a program that writes through a converted pointer, or that
  ranges into a package variable in a function literal, computes a different
  result, or panics where the conversion is refused.
- Some writes through a converted pointer to another realm's variable are refused
  though they move nothing stored: a slice, a map, or a pointer to one, to a struct
  or to an array, whether the writing realm made it or the caller passed it in. If
  the owner of the variable declares its type, so is any slice, map or pointer but a
  nil pointer. Numbers, strings, bools and functions are not affected. A writing
  realm that converts the pointer itself is refused at that conversion, by the change
  for reads.
- Copying a `/p/` package's global slice through a converted pointer is refused, as
  `T(x)` is.
- A program that uses a comparison as a named bool also computes a different
  result: the value has the named type. Its methods work, `x.(Flag)` succeeds,
  and `m[n == 1]` and `m[Flag(true)]` are one map entry.
- `f == (n == 1)` and `switch f { case n == 1: }` are right for every `f`. Before,
  they compared a `Flag` with a `bool`, which are never equal, unless `f` itself
  came from a comparison.
- `n == 1 && f` is still a `bool`, where Go gives it `f`'s type. So some valid Go is
  still refused, such as `f = n == 1 && f`. Compared as interfaces, that `bool` no
  longer equals a `Flag` that came from a comparison, which used to be a `bool` too.
- A write through a converted pointer pays one conversion and the extra copy of an
  array or struct that `T(x)` also pays. Other writes cost the same gas.
- In `a, *p = x, y`, a refused conversion comes after `a` is written, as a nil `p`
  does. A range converts its key and value before writing either.
- Values already stored with the wrong type are not repaired. Assigning to the
  variable by name stores the right type. A write through a pointer no longer
  does, even an unconverted one: the stored type is all there is to tell what the
  variable was declared as, so the write keeps it. A stored map entry whose key came
  from a comparison has a `bool` key, which `m[n == 1]` no longer finds and
  `delete(m, n == 1)` no longer removes. A stored named bool holding a `bool` no
  longer equals a comparison. If a live chain may hold such values, the upgrade
  needs its own repair.
