# ADR: Limit the own-type conversion exemption to `/r/` types and non-foreign targets

## Context

`Machine.convertValue` refuses to convert a value another realm stores
(Case 1). Otherwise a package could relabel the value with a type of its own
that has a mutator, and borrow rule #2 would run that mutator with the owner's
authority.

Case 1 exempts a value whose declared type belongs to `m.Realm`. The exemption
takes the type as a sign of ownership. For a `/r/` type that mostly holds,
since Case 2 stops other realms from converting to it. It is wrong for a `/p/`
type: any realm can give one to a value it stores, for instance to hand out a
view without mutators. `m.Realm` can also be the `/p/` package itself, while
it is borrowed to one of that package's package-level receivers (rule #2) or
init-time closures (rule #3). Then the paths match whoever owns the value, and
the conversion was let through.

Even for a `/r/` type, another realm can legitimately own a value of that type
(for example by growing a slice with `append`). If the declaring realm could
relabel that value directly to a foreign `/p/` or stdlib named type with
mutator methods (such as `pun.Slice` or `sort.StringSlice`), borrow rule #2
would still grant write authority over the owning realm's backing array.

## Decision

In the Case 1 exemption, require both:
1. `IsRealmPath(xvdt.PkgPath)`, as Case 2 does for its target type. For `/p/`,
   `/e/`, and stdlib types, `IsReadonly` alone decides.
2. `!relabelsToForeignNamed(t, m.Realm.Path)`, rejecting conversions whose
   target attaches a foreign non-immutable named type (allowing unnamed types
   like `[]string`, interfaces, immutable targets, and types declared in
   `m.Realm`).

## Alternatives considered

- **Drop the exemption.** A realm may meet a value of its own type that
  another realm stores, such as a list the other realm grew with `append`, and
  convert it to `[]string` or another type of its own. Refusing unnamed and
  same-realm conversions could break honest code, while restricting the target
  type closes the foreign-mutator relabeling exploit (a second step from
  `[]string` to `pun.Slice` is already blocked by Case 1 because `[]string` is
  not a `*DeclaredType`).
- **Keep the `/r/` exemption unrestricted on the target type.** Leaves open
  cross-realm writes when a realm converts another realm's `append`-grown
  slice of its `/r/` type directly to a foreign `/p/` or stdlib mutator type.
- **Exclude only `/p/` paths**, keeping the exemption for `/e/` (`maketx run`)
  packages and `_test` overlays. An `/e/` script can declare its own slice
  type, have a realm adopt that slice, and then convert the adopted slice
  under its own `/e/` path; excluding `/e/` via `IsRealmPath` closes that
  vector as well and matches Case 2.
- **Keep the exemption when the running code belongs to the same `/p/`
  package** (`m.Package`). This would spare the package-level receivers
  above, but it adds a second notion of who is converting to a security
  check, for a pattern with no known user.
- **Refuse to let `/p/` code run with a `/p/` package's authority.** This
  changes the borrow rules for every package-level receiver.

## Consequences

- Code running with a `/p/` package's own authority can no longer convert a
  value of that package's type unless the package owns the value. This covers
  a value the caller built in the same call, since it is the caller's: a
  package-level `Default.Do(v)` whose body converts `v` now aborts, while
  `(&T{}).Do(v)` on the caller's own receiver still works. Undeclared types
  such as `[]string` were already refused there. Reading the value, copying it
  element by element, and `[]byte` or `[]rune` to `string` still work.
- A `/r/` realm can still convert another realm's value of its own `/r/` type
  to an unnamed type (e.g. `[]string(l)`), an interface, or another type
  declared in the same realm, but can no longer relabel it directly to a
  foreign `/p/` or stdlib named type.
- `/e/` (`maketx run`) packages, stdlib packages, and `_test` overlays lose
  the exemption for their own types as well.
- **Coordinated dependencies:** Retyping a pointer to an empty local variable
  before assigning a foreign slice (`var s view.Slice; p := (*pun.Slice)(&s);
  s = foreign; p.Set(...)`) is refused by the pointer-deref relabel check,
  `checkDerefRelabel` (`pr6659_converted_pointer_read.md`), which ships in the same
  release.
- It changes whether a transaction aborts, so it needs a coordinated upgrade.
  Replaying a past transaction that used the exemption this way would give a
  different result.
- Gas is unchanged for conversions that succeed.
- `addpkg_convert_borrowed_p_realm.txtar` covers both borrow rules, slices,
  maps, named pointers, implicit conversions, `/e/` adoption, `/r/` foreign
  target refusal, and the conversions that must keep working.
