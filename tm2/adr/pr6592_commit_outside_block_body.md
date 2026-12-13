# ADR: Taking The Commit Out Of The Block Body

## Context

Every precommit signature travels twice. A validator gossips it as a vote, and
the proposer of the next height puts it in `Block.LastCommit`, inside the
block's parts. The parts are what `Block.MaxDataBytes` bounds, what consensus
gossips and what the block store keeps, so a block's size, and the limit on
it, depend on the number of validators and on the size of a signature.

With ed25519 that is about 209 bytes per validator: 31 KB of a block at 150
validators. With a post-quantum signature of a few kilobytes
(gnolang/gno#6574) the commit alone passes the 128 KB that
`MaxBlockOverheadBytes` leaves for it at about 37 validators.

The block store already keeps the commit a second time, beside the block: the
`C:<height>` record `SaveBlock` writes from `block.LastCommit`, which the
`/commit` RPC and consensus catch-up read.

This implements item 9 ("take the commit out of the block body") of
gnolang/gno#6572.

## Decision

A new consensus parameter, `Block.CommitOutsideBody`, off by default. Under it
a block's parts carry a `CommitRef` in place of `LastCommit`:

```go
type CommitRef struct {
    Round   int                // the commit's round
    Signers *bitarray.BitArray // one bit per validator of the last block
}
```

Nothing else changes in what a block commits to. `Header.LastCommitHash` is
still `Commit.Hash()`, the Merkle root over the amino bytes of each
precommit, with an empty leaf where a validator did not sign. The header, its
hash and the sign bytes of votes are the same in both forms.

### What `LastCommitHash` covers

The exact bytes of the precommits the proposer chose: signature, timestamp
and all. Two nodes can hold different valid bytes for one validator's
precommit, since a validator can sign the same vote twice with another
timestamp or, with a randomized scheme, with another signature. A node
therefore cannot assume its own copy is the one hashed. It needs the
proposer's, and the root tells it whether it has them.

### The block in memory

`Block.LastCommit` stays, and stays the commit of the block. For a block with
a ref it is not decoded from the parts: it is attached, by
`Block.AttachLastCommit`, which takes it only if it hashes to
`Header.LastCommitHash` and has a precommit exactly where the ref has a bit.
`Block.MakePartSet` and `Block.Size` leave an attached commit out.

So every reader of `block.LastCommit` (block validation, the median time,
`BeginBlock`'s `LastCommitInfo`, `SaveBlock`, block sync, the `/block` RPC's
JSON) works unchanged, and `Block.ValidateBasic` passes only on a block that
has its commit. The ref has no block ID, unlike the proposal in the issue:
`Header.LastBlockID` already holds it, and `ValidateBasic` requires the
attached commit to carry the same one.

### Consensus

When a node completes a proposal block's parts, `decodeBlockParts` attaches
the commit (`tm2/pkg/bft/consensus/last_commit.go`):

1. From the precommits of the last height the node holds, `cs.LastCommit`, if
   they are of the ref's round. This is the usual case and costs no message.
2. For any the ref names and the node lacks, from peers. A
   `LastCommitRequestMessage` names them by validator index; each comes back
   in a `LastCommitSigMessage` with a Merkle proof to `LastCommitHash`. A
   precommit is taken only with a valid proof, so a peer cannot feed the node
   one the proposer did not hash.
3. If the node lacks none and the result does not hash to `LastCommitHash`,
   one of its own copies differs from the proposer's. It then asks for every
   precommit it has no proof of. Once all are proven a mismatch means the ref
   and the hash name different commits, and the block is refused.

Until the commit is attached the node holds the complete parts and no
`ProposalBlock`, the state it is already in while parts are arriving: it
prevotes nil if the propose step times out, and it does not finalize a commit
it is waiting on. When the last precommit arrives it runs the same code as
for a last part.

The precommits fetched for a commit are kept for the height, by
`LastCommitHash`, so a block proposed again in a later round does not fetch
them again. A `LastCommitSigMessage` names the commit it belongs to, so an
answer that arrives after another block has become the proposal is kept too.
Only a decode of the proposal's own parts records what the proposal waits
for, and parts whose decode fails start no fetch.

Asking. A node asks any peer at its height or above, each at most once per
ten gossip sleeps for one commit; the first request for a commit goes out at
once. For up to 16 precommits it asks all such peers, since a duplicate
answer is small. For more, which happens only when one of its own copies
differs, it asks one peer per two gossip sleeps, and a peer not known to
hold the block (one past the height, or with every part) only after six
without another being asked. A request whose send fails is not counted.

Serving. A peer answers from its proposal, locked or valid block at that
height, or from its store for a lower one, one precommit per pass of its
gossip routine. The latest request from a peer replaces the one before it at
once, but a peer is sent no more precommits per five gossip sleeps than one
commit holds, and only for the block it works on: one at the height it
reports, or the next. A precommit whose send fails stays next to send. A peer
that does not hold the commit sends nothing.

Taking. The reactor passes a `LastCommitSigMessage` to the consensus queue
only if this node asked that peer for that commit, and no more of them than
it asked for, so unsolicited ones reach neither the queue nor the WAL.

`LastCommitSigMessage` goes through the consensus message queue, so it is
written to the WAL before it is handled and a replay attaches the same commit.

### Block form is a consensus rule

`State.ValidateBlock` requires a ref when the parameter is on and refuses one
when it is off. The form is not the proposer's choice. The parameter applies
from the block after the one whose `EndBlock` sets it, like every consensus
parameter.

Parts that hold both a commit and a ref are parts of the old form with a
field past the block's end. Before this change such a field failed the
decode after filling the block, and the commit step kept the block if it was
the one +2/3 precommitted. That is kept: consensus drops the ref and treats
the decode as failed, and `BlockStore.LoadBlock` drops the ref.

### Store, block sync, RPC

- `SaveBlock` is unchanged: it writes `C:<height-1>` from `block.LastCommit`
  in the batch that writes the parts. For a block with a ref that record is
  now the only copy.
- `LoadBlock` attaches `C:<height-1>` to a block whose parts hold a ref.
- A block-sync response is the amino form of the block, which includes an
  attached commit, so the commit travels beside the block with no new
  message. The receiver's `ValidateBasic` checks it against the header.
- `/block` returns `last_commit` as before, plus `last_commit_ref`. `/commit`
  is unchanged.

### Size bound

`MaxDataBytes` no longer bounds the commit of a block with a ref, but a
block-sync response carries both, and the p2p buffer budgets are sized to the
largest response (`maxMsgSize`, `MinSendBufferBytes`, the 20 MB send and
receive budgets). Rather than raise those for every chain:

- `Block.ValidateBasic` holds each precommit of a block with a ref to
  `MaxVoteBytes`, and their count to `MaxVotesCount`;
- `ValidateConsensusParams` requires a chain with the parameter on to keep
  `MaxDataBytes + MaxOutsideCommitBytes <= MaxBlockDataBytesLimit`, where
  `MaxOutsideCommitBytes` is that largest commit (2.46 MB today).

So the largest response is no larger than before, and `maxMsgSize` is
untouched. The default `MaxDataBytes` of 2 MB satisfies the rule.

## Measured

Empty block, ed25519, bytes of the block as its parts carry it:

| validators | commit in body | commit outside | the ref itself |
|---:|---:|---:|---:|
| 4 | 1,112 | 215 | 9 |
| 30 | 6,520 | 219 | 13 |
| 100 | 21,117 | 231 | 25 |
| 150 | 31,567 | 239 | 33 |

## Alternatives considered

- **Hash only what is the same on every node** (block ID, round, signers,
  not signatures or timestamps). No node would ever need another's bytes, but
  the block time is the median of the precommit timestamps, so the timestamps
  have to be agreed on anyway, and `LastCommitHash` would stop committing to
  the commit a light client is served.
- **Leaf hashes in the body**, so a node can tell which of its copies
  differs. 32 bytes per validator in every block, to save a full fetch in a
  case that needs a validator to sign one vote twice.
- **A separate block-sync message for the commit.** Keeps every message
  under the current cap without the parameter rule, at the cost of pairing
  two responses per height in the block pool.
- **Raising `maxMsgSize`** by the size of the largest commit. It is also
  `MinSendBufferBytes`, and the default send budget has to hold two
  responses; the change would loosen p2p bounds for chains that never turn
  the parameter on.
- **A block version instead of a parameter.** `Header.Version` is a build
  constant; a parameter can be set per chain and at a height.

## Consequences

- With the parameter off, which is the default and the state of every
  existing chain, nothing changes: the same blocks, parts, hashes and
  messages. `ConsensusParams.Hash()` is unchanged, since amino leaves out a
  false field (pinned in `TestConsensusParamsHashWithoutCommitOutsideBody`),
  and so is the parameters' JSON, which leaves the field out while it is off:
  a client built before the field existed refuses unknown fields
  (`TestConsensusParamsJSONWithoutCommitOutsideBody`).
- With it on, a block's size and `MaxDataBytes` no longer depend on the
  validator count or the signature scheme, and each signature is gossiped and
  stored once.
- A validator that lacks a precommit the proposer included cannot prevote the
  block until a peer serves it. If that takes longer than the propose
  timeout it prevotes nil for that round.
- A node catching up through consensus gossip, not block sync, commits each
  height on the first +2/3 precommits it is sent, which are often fewer than
  the next block's commit names, so it fetches the rest for most heights, at
  the cost of one request and its answer per height.
- A peer can make a node send it one commit's precommits, each with its
  proof, per five gossip sleeps, for the block the peer reports working on.
- A validator that signs one precommit twice makes the nodes that hold the
  other copy fetch the whole commit for that block.
- Turning the parameter on needs every node on a binary that knows it: an
  older one fails to decode the parts as a canonical block and stops
  following the chain. It does not fork.
- With larger signatures `MaxOutsideCommitBytes` grows with `MaxVoteBytes`
  and can pass `MaxBlockDataBytesLimit`. A change that raises `MaxVoteBytes`
  has to bound the commit some other way, such as a lower `MaxVotesCount`.

## Not in this change

- A way to turn the parameter on for a running chain. tm2 applies
  `ResponseEndBlock.ConsensusParams`, and gno.land returns none; that
  mechanism is the governed switch gnolang/gno#6572 describes for validator
  key types. Until then the parameter is set in genesis.
- A `gnogenesis` flag for it.

## Safeguard checklist

The duplicate of the commit in a block's parts goes away, so the `C:` record
becomes the only copy. What relies on it, and why it holds:

| Reader | Reliance | Holds because |
|---|---|---|
| `BlockStore.LoadBlock` | `C:<h-1>` exists for a stored block with a ref | `SaveBlock` writes it in the same batch as the meta and parts (`store.go`), and refuses a block without `LastCommit` |
| Handshake replay, `ExecCommitBlock` | `block.LastCommit` for `BeginBlock` | reads through `LoadBlock` |
| Block sync, serving | block with commit | `blockResponse` reads through `LoadBlock` |
| Consensus catch-up votes, `/commit` | `LoadBlockCommit` | unchanged |
| `/block`, event subscribers | `last_commit` in JSON | `LoadBlock`, and consensus fires `EventNewBlock` with the attached commit |
| `contribs/gnobr` rollback | deletes `C:<h>` for heights above the target | `C:<target-1>`, which block `target` needs, is below the cut; `C:<target>` is rewritten when `target+1` is saved again |
| `contribs/gnogenesis` fork | `LoadBlock` | as above |
| Block-sync deferred writes (`HoldingDB`) | the batch joins the held writes | one batch, one database: the parts and the commit reach the disk together |
| Crash between `SaveBlock` and the state save | block store ahead of state | unchanged: the record is in the block's batch |

Each database backend sees one batch per block, as before. The block store
never deletes a record, so the commit of every height a node has stays
readable.

Not verified: a network with message loss or partitions, where the fetch
would be exercised under timeouts; the tests cover the fetch on a single
node driven by hand, over the reactor against a mock peer, and a four-node
in-process network. Remote signers and `tmkms` sign votes and proposals,
whose sign bytes do not change.

## Tests

- `tm2/pkg/bft/types/commit_ref_test.go`: the parts hold no signature, a
  block hashes the same in both forms, the first block's empty ref decodes as
  a ref, `AttachLastCommit` and `ValidateBasic` refuse any other commit, the
  parameter rule, the size bound.
- `tm2/pkg/bft/state/commit_ref_test.go`: the state makes, validates and
  applies blocks with a ref, refuses the wrong form both ways, and the
  parameter applies from the next block.
- `tm2/pkg/bft/store/commit_ref_test.go`: save and load, the missing record,
  the stray ref.
- `tm2/pkg/bft/blockchain/commit_ref_test.go`: fast sync of a chain with
  refs, and the largest response fits `maxMsgSize`.
- `tm2/pkg/bft/consensus/last_commit_test.go`: a node fetches one precommit
  and prevotes; a forged precommit and a proof moved to another index are not
  taken; a node in the commit step finds its own copy differs, fetches the
  whole commit and stores the proposer's; a ref over another commit is
  refused and no longer asked for; the reactor asks a peer, takes the answer
  and serves from its round state and from its store; a node that fetched a
  precommit and locked on the block comes back from a stop with the block,
  its commit and its lock; proposal parts that start over while a precommit
  is awaited; fetched precommits kept across other blocks of the height,
  and an answer for an earlier proposal's commit; the serving budget, the
  height a peer may ask for, and a precommit from a peer that was not asked; a four-validator network; a single validator
  crashing at every WAL write.
- `gno.land/pkg/integration/commit_outside_body_test.go`: a gno.land node
  with the parameter on, read back over RPC.

Each of these was run against a broken version (proof check off, commit left
in the parts, form check off, commit not attached on load, no full fetch,
stray ref kept, fetched precommits dropped on replay, a proof checked at
another index than the one it is stored under, no completeness check on the
proposal parts, one fetch for the whole height, any decode recording the
wait, a served precommit never counted as sent, no check that a peer was
asked, answers taken for the proposal's commit only, a fetch started on a
failed decode, no serving budget, any height served, a send counted against
a replaced request, an unsent request counted as sent) and failed.
