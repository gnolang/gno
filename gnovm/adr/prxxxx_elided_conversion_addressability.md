# Addressability after identity conversion elision

## Context

The preprocessor replaces `T(v)`, where `v` already has type `T`, with `v`.
The addressability checks then see `v` and accept `&T(g)`, `T(g).Inc()` and
`T(arr)[:]`. Separately, assignment accepted fields and array elements without
checking that their base was addressable. Both gaps are noted in the
[earlier addressability decision](pr6083_addressability_at_preprocess.md).

## Decision

Mark the operand of an elided conversion with `ATTR_ELIDED_CONVERSION`. A
marked expression is unaddressable and does not get the composite literal
exception for `&`.

Assignment targets, including compound assignment, increment/decrement and
range, must be addressable, a map index, or the blank identifier.

## Alternatives considered

- Remove the elision: brings back the conversion op and changes gas.
- Elide only where the result needs no address: requires tracking context
  through enclosing selectors and indices.
- Keep the call node and skip it at runtime: changes runtime code for a
  static check.

## Consequences

Valid code evaluates and charges gas as before. The marker is not persisted.
Programs that skipped type checking and relied on the old behavior now fail
to preprocess.
