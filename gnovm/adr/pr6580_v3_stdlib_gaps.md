# ADR: Close three v3 checker gaps found by a stdlib migration

## Context

A scratch copy of the stdlib was moved to v3 signatures (each writer marked
`mut`) and run through the interrealm v3 checker. Most refusals left are the
migration's own work; three classes needed the checker or the syntax:

1. A conversion always produced a read-only value, even when it allocates
   (`[]byte(s)`, `[]byte(nil)`) or re-types a writable value. So
   `append([]byte(nil), s...)` could not be returned as `mut []byte`, and
   `delete(v, key)` in a `mut Values` method was refused, because
   preprocessing rewrites it to `delete(map[string][]string(v), key)`.
2. A variadic parameter could not be declared writable: any slice parameter
   could be `mut []T` except `...T`.
3. regexp's replace callback appends to its `dst` argument.

## Decision

1. **Conversion results** (`convYieldsMut`). `T(x)` to a slice, pointer or
   map type is `mut` when it allocates (string to slice, untyped `nil`), or
   when `x` is `mut` and neither type has `mut` below its top level. Any
   other conversion to a non-`mut` reference type projects its result via
   `ROProject(T)`, and converting to an explicit `mut` type requires
   structural inner `mut` invariance in `checkMutCompat`: under a writable
   reference every mark must match, below read-only levels too
   (`v3SameMarks`), so `mut *[]*T` and `mut *[]mut *T` do not alias.
   - Why the inner guard: an alias that changes its elements' `mut` would
     grant through one name what the other name withholds. A `mut []*T`
     re-typed as `[]mut *T` writes through pointers the original holds
     read-only; the reverse stores read-only pointers where the original
     expects writable ones. Both directions stay read-only.
   - Why no kind check: Gno refuses slice to array-pointer conversion, and
     the conversions it allows between these types keep their kind.
   - Interface targets are excluded; they keep the existing checks.
2. **`elem mut ...T`**. The qualifier scanner reads `mut` before `...` and a
   type as a qualifier, and the variadic slice type is marked `mut`. The
   callee may write the slice. Separate arguments build a fresh slice; a
   spread `f(s...)` needs a `mut` `s`, since the callee then writes the
   caller's slice, as in Go. An exported realm function cannot declare it
   (Law B1), as for `mut []T`.
   - In a v3 package `mut` is not a name (v3 ADR, D2), so this reading
     takes nothing away.
3. **Scoped callbacks need no change.** With `repl scoped func(dst mut
   []byte, m []int) mut []byte`, the existing rules accept the literals
   and let them write their captured locals.

## Alternatives

- **Rewrite each allocating conversion in the stdlib** (`[]byte{}` plus
  `append`) instead of rule 1: changes code shape at every site and leaves
  user code refused for a value that is plainly fresh.
- **`mut ...string` on url's `JoinPath` vs a local copy**: both measure the
  same (below). `mut ...string` on `(*URL).JoinPath` moves the requirement
  to the package-level `JoinPath`, then to every caller that spreads a
  read-only slice; `elems := append(...)` moves nothing. The syntax stays
  for completeness; the migration chooses per site.
- **Allow alias conversions that change inner `mut`**: unsound (rule 1).
- **Allow the alias when inner qualifiers match exactly** (`v3SameMarks`
  could judge it): no stdlib, example or test file uses an inner `mut`
  today, so the coarser guard costs nothing.
- **Compare marks only down to the first read-only level**: sound, since a
  read-only level hides what is below, but the alias's static type then
  disagrees with the stored one a `mut any` assertion sees.

## Consequences

- On the migrated stdlib copy: 209 refusals at base, 200 with rule 1 (9
  gone, 0 new), 191 once url and regexp use rules 1–3 (18 gone, 0 new).
- With the checker forced on for every VM file test (`-v3-check`), failing
  files go from 1521 to 1494, 0 new; the 27 now accepted re-type or
  allocate a slice, as in `var a nat; a = []word{0}`.
- Only v3 files are affected. One shape accepted before is refused: a
  local declared without a type from a writable conversion, then assigned
  a read-only value (`b := []byte(s); b = trim(b)`). The local is now
  `mut`, as after `make` or `&T{}`; `var b []byte = []byte(s)` keeps it
  read-only.
