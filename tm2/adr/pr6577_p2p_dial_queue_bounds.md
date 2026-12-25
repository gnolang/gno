# ADR: Bound The Dial Queue Peer Discovery Feeds, Per Source

## Context

The switch keeps a general dial queue for the addresses peer discovery shares,
the address book replayed on start, and seeds. It had no limit, and each new
address was first compared with every queued one, so each discovery response
cost more than the last: 300 responses of 30 fresh addresses left 9,000 dials
queued, and the 300th cost 269,535 comparisons.

A limit on the queue alone moves the problem. One peer sharing addresses that
never answer keeps a full queue full, since the single dial loop drains one
dial at a time: 3 seconds for an address that never answers, and up to about
9 for one that accepts and stalls the handshake, which has a 3 second limit
for each of its two steps. While it is full, every address
an honest peer shares is skipped, and the seeds wait, since a seed is dialed
only when nothing in the queue is due.

The address book adds a second path. Discovery stores every shared address,
and a restart queues the whole book. The book already keeps the addresses the
node connected to in the last day ahead of the rest, but it returned them in
map order, so after one IP shared 1,020 addresses, 10 connected peers sat at
replay positions 102 to 996 of 1,000.

## Decision

### 1. The queue holds at most 1000 dials

`maxDialQueueLen` is the default size of the address book, so a restart still
queues a full book. The limit is checked before the duplicate search, so a
response arriving at a full queue costs no comparison.

### 2. One source holds at most 30 of them

`maxDialQueuePerSource` is one discovery response. A source is the remote
address of the peer that shared the dial, keyed by `ipSource` like the
transport's bound on inbound handshakes: an IPv4 address as is, the IPv4
address a NAT64 address at `64:ff9b::/96` carries, and any other IPv6 address
masked to its /64. The peer ID is not the source, since queued dials
outlive the connection that added them, and one host reconnecting under fresh
IDs would get 30 per ID. The address book replay and the seeds carry no
source and take the 1000 alone. Discovery responses reach the queue through
`DialPeersSharedBy`, which names the sharing peer; `DialPeers` passes none.

### 3. The limits and the duplicate check share one lock

`dial.Queue.PushBounded` checks the length, the source's count and the
duplicate, and pushes, under the queue's write lock, so concurrent callers,
one per connected peer, cannot pass a limit together. The source's count is
taken by scanning the queue, at most 1000 string comparisons, rather than kept
in a map, so no way of removing an item has to release a count.

### 4. A restart dials the book newest connection first

`Store.GetPeers`, whose one caller outside tests is the replay on start,
returns the addresses sorted by when the node last held a connection to them,
newest first, and the ones it never connected to last. Every discovery round
renews the mark of each outbound peer the node holds, and the book is written
on stop, so the peers it dialed and held until the stop lead; a peer it held
inbound is never marked. An address a source got marked by answering one
dial earlier in the day comes after them, and the dial queue keeps that order.

### 5. The outbound limit is checked once per call

At the outbound peer limit, the switch skips the whole batch with one debug
line naming how many addresses it skipped; a node at its limit is in its
normal state, so a warning on every discovery response would be noise. A
slot taken while the batch is queued is caught where the peer is added, which
enforces the limit again. A batch the queue cap or the source's share
refuses stops at the first refusal, since every later address of the call is
refused the same way, and logs one debug line naming how many it skipped.

## Alternatives considered

- *Key the source on the peer ID*: honest nodes behind one NAT address keep
  separate shares, but one host reconnecting under fresh IDs gets 30 each time.
- *Key IPv6 on its /48*: a host routing a /48 holds 65,536 /64s, so 34 of them
  fill the queue; a /48 also folds unrelated hosts of one provider into one
  source.
- *A cap of 100*: a queue of dead addresses drains in 5 to 15 minutes, but a
  restart queues only a tenth of a full book.
- *Evict the oldest queued dial when full*: a flood then flushes every honest
  address queued before it.
- *Index the queue by address*: the duplicate search stops being linear, which
  the cap already bounds at 1000 comparisons.
- *Record each address book entry's source*: the book could refuse one source's
  flood, at the cost of a new stored field and a change to its eviction.
- *Dial from the address book as outbound slots free*: discovery would only
  write to the book, and the node would pick a few candidates across sources
  whenever a slot frees, so the queue would never outgrow the free slots and
  the per-source count, the cap and `DialPeersSharedBy` would go. It changes
  how discovery and the switch share work, so it is a change of its own.
- *Replay the addresses connected within `connectedExpiry` first, in map
  order*: the held peers then share the front with every address a source got
  marked that day, and a peer held more than a day ago falls among the
  addresses never connected to.

## Consequences

- 34 sources together still fill the queue, and a full queue of dead addresses
  takes up to 50 minutes to drain, up to about 150 when its listeners stall the
  handshake.
- A host connected over both IPv4 and IPv6 is two sources, 60 dials.
- One source keeping its 30 dials refilled still holds the seeds back, since a
  seed waits while any queued dial is due.
- One source can still fill the address book's entries the node never
  connected to; after a restart they queue behind the connected ones.
- After a crash rather than a stop, the saved marks can trail the last
  connection by up to 12 hours, so the held peers may come after a mark the
  node renewed later in the day.
- A mark saved while the clock ran ahead leads the replay until the clock
  passes it, and keeps the address from eviction until a day after that.
- An address skipped by either limit stays in the address book.
- Persistent peers keep their own queue and are unaffected.
