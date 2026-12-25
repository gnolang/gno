# ADR: Check a conversion again when a converted pointer is read

## Context

`T(x)` refuses to convert a value another realm stores (Case 1 in
`convertValue`). Otherwise a realm gives the value a `/p/` type of its own that
has a mutator method, and borrow rule #2 runs that method under the authority of
the realm that stores the value.

For a pointer, the check sees what the variable holds at that moment. An empty
variable passes, and it can be filled afterwards by a plain assignment, which
converts nothing. Reading through the pointer then sets the pointer's element
type on the value: in `doOpStar` for `*p`, and in `getPointerToFromTV` for a
value method called through `p` (`VPDerefValMethod`), directly or through an
interface.

`pr6504_return_call_conversion.md` declined a check at `*p`, since a check
against the reading realm refuses a pointer that another realm converted over
its own data. The check here does not have that problem.

## Decision

**A read that changes the type is checked as a conversion**, by
`checkDerefRelabel`, called on each of these paths. It refuses the read when the
value belongs to a realm other than the one that owns the variable, with the
exemption `convertValue` has for a realm's own declared type, here only for `/r/`
realms (excluding `/p/` and `/e/`) and only when the pointer's element type is
not a foreign non-immutable named type. The refusal is the same recoverable
panic.

**The check asks about the variable's owner, not the reading realm.** The owner
is the realm that converted the pointer, so the read is allowed exactly when
that realm could convert the value now. Two results follow:

- A realm can pass out a converted pointer to its own data, and any realm can
  read it.
- Handing the pointer to the realm that stores the slice, map or pointer gains
  nothing. There the value is not foreign to the reading realm, so a check against `m.Realm`
  would let the attacker's method run with that realm's authority.

**Converting a pointer to a variable another realm allocated is refused**
(Case 1b), even if the variable is empty and not stored yet. `IsReadonly` lets
such a variable through. Without Case 1b, a realm could convert a pointer to an
empty variable that a getter of the victim returned, and the variable's owner
would be the victim. The element type does not matter: borrow rule #2 runs a
pointer method as the variable's owner, so a pointer to another realm's string
variable, converted to a type with a pointer method, would lend that realm's
authority too. Reads through a pointer method need no check of their own, since
the method runs as the realm that converted the pointer.

**A variable keeps the owner it had when a pointer to it was converted.** An
object that a `maketx run` script allocates takes the owner of the realm that
stores it. That would make the storing realm the owner of a variable the script
had already converted a pointer to. The conversion marks such a new object in
memory, and storing it under another owner aborts the transaction. The mark is
needed only until the object is stored, so it is not part of the stored form. It
is set for every element kind: pointer methods run as the variable's owner
(borrow rule #2) whatever the variable holds, and unnamed structs or arrays can
hold slices, maps or pointers checked by `checkDerefRelabel`.

Types are compared before owners. The owner walk charges gas, and whether two
equal types are one Go pointer depends on what a node has cached.

## Alternatives

- **Check against `m.Realm` when reading.** Refuses honest reads in another
  realm, and misses the read done by the victim.
- **Refuse to convert a pointer to an empty variable.** Breaks correct code that
  fills the variable with its own data, and misses a variable that was filled
  with own data first and another realm's later.
- **Check when the variable is assigned.** The assignment does not know that a
  converted pointer to the variable exists.
- **Record the converting realm in the pointer.** Changes the stored form of
  every pointer.

## Consequences

- Consensus-affecting, so it needs a coordinated upgrade. It only refuses
  reads, conversions and stores that succeed today. No stored state changes, and nothing looks
  for pointers and values that were relabelled and stored before the upgrade.
- A read alone is refused, as `T(x)` alone is: `y := *p` panics if `p` was
  converted and the variable holds another realm's slice, map, pointer or unnamed struct.
- "Another realm's" is about who allocated the value, as in `T(x)`. It includes a
  value another realm returned but never stored, and a `/p/` package's
  package-level data.
- A realm that converts a pointer to a variable of its own type to another
  package's type, such as `(*sort.IntSlice)(&x)`, can no longer read through it
  a value another realm grew with `append`.
- Case 1b refuses conversions that worked before. A realm can no longer retype a
  pointer to a variable that another realm allocated, such as the `&s` returned
  by `func Box(s []int) *[]int`, whether the variable is empty or holds the
  caller's own data. A `/p/` method allocates in the realm
  of the object it is called on, so its variables count as that realm's.
- That holds for a realm's own type too. With `type List []int` in a realm, a
  method doing `(*[]int)(l)` on its receiver `l *List` is refused when another
  realm declared the variable. `*l = append(*l, i)` still depends only on who may
  write the variable.
- A `/p/` package's package-level variables belong to that package, so code run
  by a realm cannot retype a pointer to one, including the package's own
  functions. `IsReadonly` refused this before.
- A run script that converts a pointer to its own variable can no longer have a
  realm store that variable, nor the struct or array it is part of. This
  includes a conversion made by a `/p/` function the script calls. Storing it
  without the conversion, or a copy of the value, works.
- The check covers what `convertValue` covers, reads through a converted pointer
  only. Writes through one are a separate change.
