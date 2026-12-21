# ADR: Count weekly users by block time

## Context

Package cards show how many distinct addresses called a realm in the last
seven days. Cards and the chain map share the activity scan described in
[the chain map ADR](pr6283_gnoweb_chain_map.md). Extrapolating the last
20,000 blocks to a week can include older calls when blocks speed up or
miss recent calls when they slow down.

## Decision

Anchor the week to the indexed tip. Count from the first block whose time
is at least the tip time minus seven days, through the tip inclusive.
[Block validation](../../tm2/pkg/bft/state/validation.go) requires each
successive block time to increase. A block exactly at the cutoff therefore
settles the search.

Probe 20,000 heights back, or height one on a shorter chain. If the probe
is inside the week and above height one, estimate the start from the
recent block rate. When the estimate is inside the week too, check its
predecessor. At a steady rate that often settles the boundary.

Halve the remaining interval until two known block times bracket the
cutoff. Then alternate between interpolating the height from those times
and halving the interval. Each lookup narrows the interval using the
block's actual time. Stop at an exact match or when the bounds are
adjacent, and keep the first included block's time.

An [upgraded chain](../../tm2/pkg/bft/state/state.go) can start above
height one. A missing probe can predate that chain, so narrow the search
toward the tip. Only accept the result if a higher block at or before the
cutoff proves the missing height falls outside the week. Otherwise fail
the refresh, since the indexer cannot distinguish an initial height from
missing history.

## Alternatives considered

Labelling the count as an estimate and displaying the measured span would
keep the same query cost. Readers would still be comparing different time
spans across refreshes. Walking from the estimate one block at a time can
take many requests when the rate changes sharply. Binary search alone
can take about 20 sequential lookups even when the estimate misses by
only a few hundred blocks.

## Consequences

The shared scan applies the same cutoff to callers, calls and gas.
Interpolation saves round trips when the block rate varies slightly.
The midpoint steps keep the worst-case lookup count logarithmic even
across a long halt. Errors other than a missing height fail the refresh
immediately. The existing timeout and cache still apply. Unread
transaction bands still make counts lower bounds.
The card still estimates the time of a call between the window endpoints.
