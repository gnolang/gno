# Skip deleted successors during map range

## Context

A map range walks the insertion-order list. If the body deletes the current
entry, the iterator still holds that entry. Deleting its successor then
updates the live list but leaves the iterator pointing at the deleted
successor through `Next`. In [#6618](https://github.com/gnolang/gno/issues/6618)
the first iteration empties the map, yet two more iterations read removed
values. Go skips entries removed before the loop reaches them.

## Decision

`MapList.Remove` keeps `Next` and points the detached entry's `Prev` at
itself. A live entry can never be its own predecessor. When
`OpRangeIterMap` encounters this marker, it advances the cursor and stays
at the end of the loop body. The next dispatch checks the following link.
This skips assignment and body execution while retaining the existing
per-dispatch gas charge, even for a chain of removed entries.

## Alternatives considered

Clearing `Next` would lose surviving entries. Looking up each key again
would repeat key computation and require special handling for NaN and
for a deleted key reinserted as a new entry. A separate flag would grow
the list item. The backward link is already unused after removal.

## Consequences

The live list keeps its order and serialized representation. A transaction
that previously processed removed values can produce different state and
consume different gas. **This requires a coordinated upgrade.** Maintainers
decide when to schedule it.

We ran the [issue program](../tests/files/map_range_delete.gno) as
`main.gno` without the output directive, using a fresh store for each
`RunFiletest` call. It used 61,568 gas before the fix and 34,664 after it.
Both runs started with the same three entries and ended with an
empty map. The body ran once instead of three times, reading 10 instead of
a total of 60. The result is `visits 1 empty true readAll false`. A separate
control program used 48,707 gas on both versions. Its first loop deleted
only the current key. Its second loop used a fresh map and deleted only
the successor on the first visit. No gas constants changed.
