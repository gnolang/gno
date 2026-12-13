# Preserve values in Amino deep copies

## Context

Before #6152, `DeepCopy` reused map values and slice backing arrays. It
visited slice elements recursively, then discarded the result. Keeping
the recursive copies exposed three problems (#6616).

- Map entries and concrete values inside interfaces are unaddressable.
  The copier could miss a pointer receiver on `UnmarshalAmino`.
- All fields of `big.Int` are private. Walking exported fields turned 42
  into 0 even for a pointer to the integer.
- Some kinds caused a panic when the copier reached them. This was new for
  map values. Slices of functions or complex numbers already panicked.

## Decision

Give map values and concrete interface values an addressable temporary so
the existing Amino hooks can run. A hook error still panics and a matching
`DeepCopy` method still takes precedence.

Use `big.Int.Set` to copy the magnitude and sign into independent storage.
Assign complex numbers and `uintptr` by value. Assign channels and functions
as Go does, preserving the channel or closure they refer to. Replacing a
source entry leaves the copied map or slice intact.

## Alternatives considered

An addressable temporary alone cannot copy `big.Int`, which has no Amino
hooks. Reusing all entries would bring back the aliasing fixed in #6152.
Copying private fields indiscriminately could also share mutable state
that the copier cannot see.

## Consequences

These cases belong to the recursive copier so they also work inside
nested values. In particular, copying a standalone struct with a `*big.Int`
field now preserves the integer, correcting a loss that predates #6152.
Interface values can now run previously skipped Amino hooks. The ordinary
struct walk still skips unexported fields. Map keys are still assigned
directly, and unsafe pointers remain unsupported.
