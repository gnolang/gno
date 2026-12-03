# ADR-prxxxx: Bound the memory block sync holds in unverified blocks

## Context

During fast sync, `BlockPool` keeps up to `maxTotalRequesters` (600) requesters,
and each stores the block a peer sent for its height until the pool reaches that
height and checks the next block's commit. Nothing bounded the total size of
those blocks. A response may take up to `maxMsgSize`, 8 MiB plus 64 KiB, on the
wire, and a commit can have been signed over a block that large: `MaxDataBytes`
may have been higher when it was committed, so a per-block check against the
current `MaxDataBytes` would refuse history the chain holds.

The wire size also understates memory. Amino decodes each tx into its own slice,
so an empty tx that takes 2 wire bytes holds a 24-byte slice header plus a slot
in a backing array that grows past its length. Measured on this branch, a block
of 262144 empty txs is 524389 bytes on the wire and holds 6.6 MB once decoded.
A response at `maxMsgSize` of empty txs is charged 215.9 MB by the rule below.

A peer the pool asked can answer every height but the lowest two with such
blocks and withhold those two: the pool holds every answer, unverified, until it
reaches it.

## Decision

The pool charges each stored block `decodedBytes`: its `Block` and `Commit`
structs, its wire size plus a quarter, and per tx and precommit slot its
header, its struct and 16 bytes, which covers Go's size-class rounding.
Measured against the live heap after a collection, the charge is at least what
the decode keeps alive, for a bare block, empty, 9-byte, 33-byte and 32769-byte
txs, nil and signed precommits.

Each height the pool holds claims room in a budget, `maxBlockBytes`, 512 MiB,
from when its requester is made until its block is popped: the cost of its
stored block, else room for the block it expects.

* Requesters are made in height order. A height above `pool.height+1` is made
  only when the budget has room for `unseenCost` beyond what the heights waiting
  for room want, and it claims that.
* A block within its height's claim is stored, and the claim shrinks to its
  cost. A larger one is stored if the budget has room for the difference beyond
  what the heights below it waiting for room want; otherwise it is turned away:
  not stored, the peer's pending count given back, and the height waits for
  room for that block's cost.
* Room that frees goes to the waiting heights lowest first, stopping at the
  first that does not fit, and no height is made while one waits. A waiting
  height's requester sleeps until it is given room, then asks again.
* A request redone after its peer is removed keeps its height's claim.
* `pool.height` and `pool.height+1`, the two blocks the pool verifies next, are
  made, given room and stored whatever the budget, so the pool never stalls on
  the blocks held above them.

`unseenCost` is an even share of the budget at start, then the larger of a
quarter over the last popped block's cost and seven eighths of its previous
value. A popped block is one a commit verified, so only the peer that sent it
moves `unseenCost`, and by no more than the padding amino accepts in that
block's encoding.

The pool then holds at most `maxBlockBytes` plus the two blocks verified next in
unverified blocks. Every path still verifies blocks as before, so the blocks the
node applies, its state and its app hash do not change.

## Alternatives considered

* Refuse a block larger than the current `MaxDataBytes`: refuses blocks committed
  before the parameter was lowered.
* A per-peer budget: the total then grows with the number of peers.
* Hold each block as its wire bytes and decode at verification: the charge
  becomes exact, but `Receive` validates the header before storing, and every
  block would be decoded twice.
* Size the requester window by bytes rather than reserving per request: bounds
  only what honest blocks hold, since a peer chooses the size of what it sends.
* Reserve room per request, when a peer is picked for a height: room that frees
  goes to whichever waiting request polls first, usually a far height, whose
  stored block then holds it until sync reaches it. With 40 honest peers 20 ms
  away and room for 20 blocks, sync fetched 1.3 blocks per round trip, against
  16.9 with claims made in height order; with room for 60, 3.3 against 45.1.
* Admit a request only if the room also covers the heights below it still
  waiting: 16.6 and 44.7, but each of up to 600 requests polling every 2 ms
  scans the window under the pool's lock.
* Cap the requester window at what the budget holds at `unseenCost`: 14.1 and
  44.6, but turned-away heights still compete in it for room.
* Reserve nothing for a height not turned away: the bound holds, but with
  honest peers and a budget that binds, sync downloaded 1.92 to 1.97 times the
  bytes it needed, measured over 3000 heights. Reserving the last popped
  block's cost instead measured 1.39 to 1.63 once block sizes vary.

## Consequences

* A chain whose blocks reach the budget holds fewer blocks ahead: 600 stored
  blocks fit up to about 874 KiB decoded each, and 600 heights made, each
  claiming a quarter over the blocks popped, up to about 699 KiB.
* A peer's block that does not fit is downloaded again. A step from 1000-byte
  blocks to blocks the budget holds 40 of downloaded the large blocks 1.92
  times over, since the heights asked before the step claim the small size.
* A turned-away block is never verified, so the peer that sent it is not
  stopped for it. Its height waits for room for the cost that peer chose, and
  until it gets it, or is verified next, no height above it is made.
* A full budget leaves no request polling for room: no height is made, and a
  waiting height sleeps until it is given room.
* `decodedBytes` follows amino's decode shape and Go's size classes: a change to
  either can make it undercount, which `TestDecodedBytesCoversDecode` measures.
