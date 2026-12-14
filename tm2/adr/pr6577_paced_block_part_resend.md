# ADR-pr6577: Pace a block part a peer asks for again

## Context

The consensus reactor sends a peer the parts of a block it is missing, from
the current proposal or, for a peer behind this node, from the block store.
The record of which parts the peer holds is `PeerRoundState.ProposalBlockParts`,
and the peer's own messages overwrite it: `ApplyNewRoundStepMessage` clears it
on any height or round change, and `ApplyNewValidBlockMessage` replaces it.
Both send paths in `gossipDataRoutine` loop with no sleep while a part is
missing.

So one `NewRoundStepMessage` with a higher round, under 40 bytes, or one
`NewValidBlockMessage` with an empty bit array, makes the node read and send
the whole block again at once, and the peer can repeat it without limit.

## Decision

`PeerState` keeps a budget of block parts per peer, counted by this node:
one for the current proposal and one for the block store, each keyed by the
block's `PartSetHeader`. A budget holds four copies of the block and gets one
part back per `PeerBlockPartResendInterval`, a consensus setting of its own,
100 ms by default. A part is taken from it before it is loaded and sent; when
none is left, the send path sleeps until one comes back and picks its part
again.

Four copies, because an honest peer clears or shrinks its record more than
once in the common cases, and those copies must stay at full speed:

- A peer one height behind drops the first copy, since it holds no part set
  until `enterCommit`, which then announces an empty one.
- A peer that enters a new round wipes its parts in `enterNewRound`, and the
  same block may be proposed again.
- A peer still downloading a block at a polka announces the parts it holds on
  every later prevote, since its `ValidRound` only moves once it holds the
  whole block. Each announcement drops the parts still in flight from this
  node's record, and they are sent again: with two announcements while 3 and
  5 of 16 parts have arrived, 1.5 copies go out on top of the first.

A peer that keeps clearing its record gets one part per interval on each send
path, 10 a second per path at the default 100 ms. The two paths keep separate
budgets, so that sending on one never restarts the other's. Nothing a peer
sees on the wire changes except the timing, and no state, hash or transaction
result moves.

The refill interval is not `PeerGossipSleepDuration`, the interval the gossip
loop sleeps when it has nothing to send. Mainnet `gnoland-1` requires that
setting at 10 ms chain-wide, as recent testnets did, and at 10 ms a budget
gives back 100 parts a second, about 6.5 MB/s, more than the connection's
5 MB/s send rate, so the budget would never run out there.

## Alternatives considered

Keep the bit array across a round change and merge a same-header
`NewValidBlockMessage` into it with `Or`. Rejected: after the honest wipe
described above, a node that already sent the peer every part sends it none
again, and `SetHasProposal`, which returns early while the bit array is set,
never takes the header of a new round's proposal.

A budget of one copy. Rejected: the first two honest cases above would get
their second copy at one part per interval, 3.1 s for a 2 MB block, against
the default 3.5 s propose timeout of round 1.

A budget of two copies. Rejected: two polka announcements during the download
spend most of the second copy, so when round 1 re-proposes a 2 MB block, it
reaches that peer at one part per interval, in about 3 s.

Pace only the catch-up path. Rejected: a `NewValidBlockMessage` with an empty
bit array resets the current proposal's record the same way, as often as the
peer sends it while this node stays at that height.

## Consequences

Per connection and per send path, a peer can pull a block it already has at
one part per `PeerBlockPartResendInterval`, plus four copies each time it waits
long enough for the budget to refill. A peer stepping its announced height
forward gets four fast copies of each stored block it passes. A new connection
starts with a full budget. A `PeerBlockPartResendInterval` of 0 turns the
budget off.

An honest peer outruns the budget when more prevotes follow a polka during its
download, as in a larger validator set, or when a third round re-proposes the
same block. The parts beyond four copies are served from what the budget
refilled since, one part per interval: 31 parts a 2 MB block needs after
3.1 s.

Fast-sync block requests on the blockchain channel are out of scope.
