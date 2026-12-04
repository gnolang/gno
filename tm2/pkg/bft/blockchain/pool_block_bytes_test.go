package blockchain

import (
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	p2pTypes "github.com/gnolang/gno/tm2/pkg/p2p/types"
)

// blockAt returns a block with nothing but its height.
func blockAt(height int64) *types.Block {
	return &types.Block{Header: types.Header{Height: height}, LastCommit: &types.Commit{}}
}

// costOf returns what a bare block of wire bytes is charged: wire plus a
// quarter, and its fixed Block and Commit.
func costOf(wire int) int64 {
	return decodedBytes(blockAt(1), wire)
}

// makeTo makes the requesters up to height in height order, as
// makeRequestersRoutine does, and reports whether the budget let it.
func makeTo(pool *BlockPool, height int64) bool {
	for pool.height+pool.requestersLen() <= height {
		if !pool.makeNextRequester() {
			return false
		}
	}
	return true
}

// pickAt picks a peer for height, making the requesters up to it first.
func pickAt(pool *BlockPool, height int64) *bpPeer {
	if !makeTo(pool, height) {
		return nil
	}
	return pool.pickIncrAvailablePeer(pool.requesters[height])
}

// storedBytes returns the cost of the blocks the requesters hold.
func storedBytes(pool *BlockPool) int64 {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()
	var stored int64
	for _, r := range pool.requesters {
		if r.getBlock() != nil {
			stored += r.claim
		}
	}
	return stored
}

// claimedBytes returns the room the heights claim.
func claimedBytes(pool *BlockPool) int64 {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()
	return pool.claimed
}

// newBudgetPool returns a pool, not started, with a budget of maxBytes, each
// height claiming unseenCost when its requester is made, and peer at height.
func newBudgetPool(maxBytes, unseenCost int64, peer p2pTypes.ID, height int64) *BlockPool {
	pool := NewBlockPool(1, make(chan BlockRequest, 1), make(chan peerError, 1))
	pool.maxBytes = maxBytes
	pool.unseenCost = unseenCost
	pool.SetPeerHeight(peer, height)
	return pool
}

// serve answers each request on requestsCh with answer, and removes each peer
// reported on errorsCh, until pool stops.
func serve(pool *BlockPool, requestsCh <-chan BlockRequest, errorsCh <-chan peerError, answer func(BlockRequest)) {
	go func() {
		for {
			select {
			case <-pool.Quit():
				return
			case err := <-errorsCh:
				pool.RemovePeer(err.peerID)
			case req := <-requestsCh:
				answer(req)
			}
		}
	}()
}

// blockResponseWith returns a block response at height with txs txs of txSize
// bytes and the given precommits.
func blockResponseWith(height int64, txs, txSize int, precommits []*types.CommitSig) []byte {
	data := make(types.Txs, txs)
	for i := range data {
		data[i] = make(types.Tx, txSize)
	}
	block := types.MakeBlock(height, data, &types.Commit{Precommits: precommits})
	return amino.MustMarshalAny(&bcBlockResponseMessage{Block: block})
}

// signedPrecommits returns n precommits shaped as validators sign them.
func signedPrecommits(n int) []*types.CommitSig {
	precommits := make([]*types.CommitSig, n)
	for i := range precommits {
		precommits[i] = &types.CommitSig{
			Type:           types.PrecommitType,
			Height:         2,
			BlockID:        types.BlockID{Hash: make([]byte, 32), PartsHeader: types.PartSetHeader{Total: 1, Hash: make([]byte, 32)}},
			Timestamp:      time.Unix(1, 0).UTC(),
			ValidatorIndex: i,
			Signature:      make([]byte, 64),
		}
	}
	return precommits
}

// decodeBlock decodes a block response as Receive does.
func decodeBlock(bz []byte) *types.Block {
	msg, err := decodeMsg(bz)
	if err != nil {
		panic(err)
	}
	return msg.(*bcBlockResponseMessage).Block
}

// liveHeapBytes returns the bytes the live heap holds after a collection.
func liveHeapBytes() int64 {
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return int64(stats.HeapAlloc)
}

// decodedBytes covers what a decode keeps alive, many times the bytes on the
// wire for empty txs or nil precommits.
func TestDecodedBytesCoversDecode(t *testing.T) {
	// Copies average the collector's noise out, a bare block's most.
	for _, tc := range []struct {
		name                string
		copies, txs, txSize int
		precommits          []*types.CommitSig
	}{
		{"bare block", 4000, 0, 0, nil},
		{"txs=4096", 20, 1 << 12, 0, nil},
		{"txs=32768", 20, 1 << 15, 0, nil},
		// Sizes the heap rounds up the most: to 16, 48 and 40960 bytes.
		{"9-byte txs", 20, 1 << 14, 9, nil},
		{"33-byte txs", 20, 1 << 14, 33, nil},
		{"32769-byte txs", 20, 1 << 4, 32769, nil},
		{"nil precommits", 20, 0, 0, make([]*types.CommitSig, types.MaxVotesCount)},
		{"signed precommits", 20, 0, 0, signedPrecommits(types.MaxVotesCount)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bz := blockResponseWith(3, tc.txs, tc.txSize, tc.precommits)
			blocks := make([]*types.Block, tc.copies)
			before := liveHeapBytes()
			for i := range blocks {
				blocks[i] = decodeBlock(bz)
			}
			held := (liveHeapBytes() - before) / int64(tc.copies)
			cost := decodedBytes(blocks[0], len(bz))
			t.Logf("wire %d, held %d, cost %d", len(bz), held, cost)
			assert.LessOrEqual(t, held, cost)
			runtime.KeepAlive(blocks)
		})
	}
}

// Blocks held above the two heights verified next, which the peer withholds,
// stay within the budget at three sizes; those two are stored past the budget.
func TestPoolHoldsUnverifiedBlocksWithinBudget(t *testing.T) {
	const (
		budget = 2 << 20
		top    = 60
	)
	for _, txs := range []int{1 << 12, 1 << 14, 1 << 16} {
		t.Run(fmt.Sprintf("txs=%d", txs), func(t *testing.T) {
			requestsCh := make(chan BlockRequest, maxTotalRequesters)
			pool := NewBlockPool(1, requestsCh, make(chan peerError, 1000))
			pool.maxBytes = budget
			pool.unseenCost = 1 // as after a first pop of a tiny block
			require.NoError(t, pool.Start())
			t.Cleanup(func() { pool.Stop() })

			const peer = p2pTypes.ID("peer")
			var (
				mtx   sync.Mutex
				asked = map[int64]int{}
			)
			bz := blockResponseWith(3, txs, 0, nil) // empty txs, 2 bytes each on the wire
			serve(pool, requestsCh, nil, func(req BlockRequest) {
				mtx.Lock()
				asked[req.Height]++
				mtx.Unlock()
				if req.Height > 2 {
					block := decodeBlock(bz)
					block.Height = req.Height
					pool.AddBlock(req.PeerID, block, len(bz))
				}
			})
			pool.SetPeerHeight(peer, top)

			// Settled once a block was turned away, so no height is made above
			// it, and every height made above the two withheld holds a block or
			// waits for room.
			require.Eventually(t, func() bool {
				pool.mtx.Lock()
				defer pool.mtx.Unlock()
				if pool.wanted == 0 {
					return false
				}
				for h, r := range pool.requesters {
					if h > 2 && r.getBlock() == nil && r.turnedAwayCost <= r.claim {
						return false
					}
				}
				return true
			}, 30*time.Second, time.Millisecond) // the serve goroutine decodes every block; -race slows that past 5s
			time.Sleep(50 * time.Millisecond) // any request asked again would be sent by now

			assert.LessOrEqual(t, storedBytes(pool), int64(budget))
			mtx.Lock()
			for h, n := range asked {
				assert.Equal(t, 1, n, "height %d asked again with no room for its block", h)
			}
			mtx.Unlock()

			// The two heights verified next are stored past the budget.
			cost := decodedBytes(decodeBlock(bz), len(bz))
			for h := int64(1); h <= 2; h++ {
				block := decodeBlock(bz)
				block.Height = h
				pool.AddBlock(peer, block, len(bz))
			}
			first, second := pool.PeekTwoBlocks()
			require.NotNil(t, first)
			require.NotNil(t, second)
			counted := storedBytes(pool)
			assert.LessOrEqual(t, counted, budget+2*cost)

			// What the stored blocks hold in memory, measured by dropping
			// them: the peer's removal clears every request made to it.
			withBlocks := liveHeapBytes()
			pool.RemovePeer(peer)
			require.Eventually(t, func() bool {
				return storedBytes(pool) == 0
			}, 5*time.Second, time.Millisecond)
			held := withBlocks - liveHeapBytes()
			t.Logf("held %d bytes in unverified blocks, %d by the pool's count", held, counted)
			assert.LessOrEqual(t, held, counted)
		})
	}
}

// A block too large for its height's claim, with no room for the difference,
// is turned away: the peer's count goes back and the request stays pending.
// The height is not asked again, no height is made above it, and a block above
// it does not take the room it waits for, until the pool gives it that room,
// at the latest once it is one of the two heights verified next.
func TestTurnedAwayHeightWaitsForRoom(t *testing.T) {
	t.Parallel()

	const peer = p2pTypes.ID("peer")
	big := costOf(799)
	pool := newBudgetPool(big+2, 1, peer, 5) // unseenCost as after a first pop
	for h := int64(1); h <= 4; h++ {
		require.NotNil(t, pickAt(pool, h))
	}

	// One byte over the room the four 1-byte claims leave.
	pool.AddBlock(peer, blockAt(3), 799)
	r3 := pool.requesters[3]
	require.Nil(t, r3.getBlock())
	require.Equal(t, p2pTypes.ID(""), r3.getPeerID())
	require.Equal(t, int32(3), pool.peers[peer].numPending)
	require.Equal(t, int32(4), pool.numPending.Load(), "the request turned away is still pending")
	require.True(t, pool.waitsForRoom(r3))
	require.Nil(t, pickAt(pool, 3), "asked again with no room for its block")
	require.False(t, pool.makeNextRequester(), "a height made above one waiting for room")

	// A block above it that would fit alone leaves it the room it waits for.
	pool.AddBlock(peer, blockAt(4), 10)
	r4 := pool.requesters[4]
	require.Nil(t, r4.getBlock())
	require.True(t, pool.waitsForRoom(r4))

	// The heights verified next are stored past the budget.
	for h := int64(1); h <= 2; h++ {
		pool.AddBlock(peer, blockAt(h), 799)
		require.NotNil(t, pool.requesters[h].getBlock())
	}
	require.Equal(t, 2*big, storedBytes(pool))

	// Once 3 is verified next it gets its room whatever the budget, and 4
	// still waits.
	pool.PopRequest()
	require.False(t, pool.waitsForRoom(r3))
	require.Len(t, r3.roomCh, 1, "its requestRoutine is woken")
	require.NotNil(t, pickAt(pool, 3), "not asked again once verified next")
	require.True(t, pool.waitsForRoom(r4))
}

// A height made claims a quarter over the largest block popped lately, a block
// over its claim is stored when the budget has room for the difference, and a
// smaller block popped lowers what the heights made next claim by an eighth.
func TestUnseenCostFollowsPoppedBlocks(t *testing.T) {
	t.Parallel()

	popped, small := costOf(600), costOf(10)
	unseen := popped + popped/4
	over := costOf(1000) // over the claim, under it and a half
	require.Greater(t, over, unseen)
	require.Less(t, over, unseen+unseen/2)
	const peer = p2pTypes.ID("peer")
	pool := newBudgetPool(small+2*unseen+unseen/2, 0, peer, 5) // unseenCost 0, so the block popped sets it
	for h := int64(1); h <= 2; h++ {
		require.NotNil(t, pickAt(pool, h))
	}
	pool.AddBlock(peer, blockAt(1), 600)
	pool.AddBlock(peer, blockAt(2), 10)
	pool.PopRequest()
	require.Equal(t, unseen, pool.unseenCost)

	// 3 is verified next, 4 fits beside it, 5 does not.
	require.NotNil(t, pickAt(pool, 4))
	require.Equal(t, small+2*unseen, claimedBytes(pool))
	require.False(t, pool.makeNextRequester(), "made with no room for a block like the one popped")

	// Over its claim: stored, as the budget has room for the difference.
	pool.AddBlock(peer, blockAt(4), 1000)
	require.NotNil(t, pool.requesters[4].getBlock())
	require.Equal(t, small+unseen+over, claimedBytes(pool))

	// A smaller block popped lowers the claim by an eighth.
	require.Less(t, small+small/4, unseen-unseen/8)
	pool.PopRequest()
	require.Equal(t, unseen-unseen/8, pool.unseenCost)
}

// A height waiting for room gets it, claiming the block turned away there, as
// soon as that block has room, while it is still above the two heights verified
// next; the smaller block it then gets shrinks its claim.
func TestTurnedAwayHeightAskedAgainOnRoom(t *testing.T) {
	t.Parallel()

	const peer = p2pTypes.ID("peer")
	first, second, turned := costOf(640), costOf(8), costOf(400)
	pool := newBudgetPool(first+second+turned, 1, peer, 5) // unseenCost as after a first pop
	for h := int64(1); h <= 4; h++ {
		require.NotNil(t, pickAt(pool, h))
	}
	pool.AddBlock(peer, blockAt(1), 640)
	pool.AddBlock(peer, blockAt(2), 8)
	pool.AddBlock(peer, blockAt(4), 400) // one byte over the room left
	r4 := pool.requesters[4]
	require.Nil(t, r4.getBlock())
	require.True(t, pool.waitsForRoom(r4))

	pool.PopRequest()
	require.False(t, pool.waitsForRoom(r4), "still waiting once its block has room")
	require.Equal(t, turned, r4.claim, "claims the block turned away, not a quarter over the one popped")
	require.NotNil(t, pickAt(pool, 4))

	pool.AddBlock(peer, blockAt(4), 10)
	require.NotNil(t, r4.getBlock())
	require.Equal(t, costOf(10), r4.claim)
	require.Zero(t, r4.turnedAwayCost)
}

// A request cleared when its peer is removed keeps its height's claim, so the
// block asked again is stored though the budget is full.
func TestResetKeepsClaim(t *testing.T) {
	t.Parallel()

	const p, q = p2pTypes.ID("p"), p2pTypes.ID("q")
	pool := newBudgetPool(2+costOf(0), 1, p, 3) // unseenCost as after a first pop
	require.NotNil(t, pickAt(pool, 3))
	r3 := pool.requesters[3]
	pool.AddBlock(p, blockAt(3), 0)
	require.NotNil(t, r3.getBlock())
	require.Equal(t, pool.maxBytes, claimedBytes(pool), "the budget is full")

	pool.RemovePeer(p)
	<-r3.redoCh // requestRoutine takes the removal's redo
	r3.reset()
	require.Nil(t, r3.getBlock())
	require.Equal(t, pool.maxBytes, claimedBytes(pool), "the claim was given back with the block")

	pool.SetPeerHeight(q, 3)
	require.NotNil(t, pickAt(pool, 3))
	pool.AddBlock(q, blockAt(3), 0)
	require.NotNil(t, r3.getBlock(), "the block asked again waited for room")
}

// Room that frees goes to the heights waiting for it lowest first, and a
// waiting height that does not fit keeps it from every height above.
func TestRoomGoesToLowestWaitingHeight(t *testing.T) {
	t.Parallel()

	unseen := costOf(1000)
	want := costOf(2000) - unseen // what a 2000-byte block wants beyond its claim
	const peer = p2pTypes.ID("peer")
	for _, tc := range []struct {
		name               string
		wire3, wire4       int // the blocks turned away at 3 and 4
		granted3, granted4 bool
	}{
		{"lowest first", 2000, 2000, true, false},
		{"not past one that does not fit", 4000, 1001, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Room for four claims and want-1 more: neither block fits.
			pool := newBudgetPool(4*unseen+want-1, unseen, peer, 5)
			for h := int64(1); h <= 4; h++ {
				require.NotNil(t, pickAt(pool, h))
			}
			pool.AddBlock(peer, blockAt(3), tc.wire3)
			pool.AddBlock(peer, blockAt(4), tc.wire4)
			r3, r4 := pool.requesters[3], pool.requesters[4]
			require.True(t, pool.waitsForRoom(r3))
			require.True(t, pool.waitsForRoom(r4), "stored in the room a lower height waits for")

			// A block smaller than its claim gives room back: enough for
			// one 2000-byte block, not two.
			pool.AddBlock(peer, blockAt(2), 0)
			require.Equal(t, tc.granted3, !pool.waitsForRoom(r3), "height 3 given room")
			require.Equal(t, tc.granted4, !pool.waitsForRoom(r4), "height 4 given room")
			require.False(t, pool.makeNextRequester(), "a height made above one waiting for room")
		})
	}
}

// A redo left queued when a request is cleared is dropped, so the redo that
// removes its next peer still reaches it.
func TestResetDropsStaleRedo(t *testing.T) {
	t.Parallel()

	const peer = p2pTypes.ID("peer")
	pool := newBudgetPool(2*costOf(0), 1, peer, 3) // unseenCost as after a first pop
	require.NotNil(t, pickAt(pool, 3))
	bpr := pool.requesters[3]

	// peer is removed, requestRoutine takes its redo, and peer's answer,
	// already decoded, is turned away before the routine resets the request.
	pool.RemovePeer(peer)
	<-bpr.redoCh
	pool.AddBlock(peer, blockAt(3), 4000)
	bpr.reset()
	require.Empty(t, bpr.redoCh)
}

// A redo queued before a block is popped and taken after it counts no request
// pending: no block is stored at a popped height, so nothing would release it.
func TestPoppedRequestRedoCountsNothingPending(t *testing.T) {
	t.Parallel()

	const peer = p2pTypes.ID("peer")
	pool := newBudgetPool(2*costOf(0), 1, peer, 3)
	require.NotNil(t, pickAt(pool, 1))
	bpr := pool.requesters[1]
	pool.AddBlock(peer, blockAt(1), 0)
	require.Zero(t, pool.numPending.Load())

	// peer is removed, and the pool pops its block before requestRoutine
	// takes the redo the removal queued and resets the request.
	pool.RemovePeer(peer)
	pool.PopRequest()
	<-bpr.redoCh
	bpr.reset()
	require.Zero(t, pool.numPending.Load())
}

// A block within its height's claim is stored even after the heights verified
// next took room past the budget, and one byte over it is not.
func TestClaimedBlockFitsAfterNextToVerify(t *testing.T) {
	t.Parallel()

	cost := costOf(40)
	const peer = p2pTypes.ID("peer")
	pool := newBudgetPool(4*cost, cost, peer, 4)
	for h := int64(1); h <= 4; h++ {
		require.NotNil(t, pickAt(pool, h))
	}
	for h := int64(1); h <= 2; h++ {
		pool.AddBlock(peer, blockAt(h), 400) // over their claims, stored as verified next
		require.NotNil(t, pool.requesters[h].getBlock(), "height %d", h)
	}
	require.Greater(t, claimedBytes(pool), pool.maxBytes)

	pool.AddBlock(peer, blockAt(3), 40)
	require.NotNil(t, pool.requesters[3].getBlock())
	require.Equal(t, cost+1, costOf(41))
	pool.AddBlock(peer, blockAt(4), 41)
	require.Nil(t, pool.requesters[4].getBlock())
}

// A peer that times out is removed when it times out, its requests asked
// again, though the report its timeout sends the switch is lost, as for a peer
// the switch no longer holds, and no request is left to pick a peer: every
// height but the two it holds has its block.
func TestTimedOutPeerRemovedAtTimeout(t *testing.T) {
	t.Parallel()

	const p, q = p2pTypes.ID("p"), p2pTypes.ID("q")
	pool := newBudgetPool(maxBlockBytes, 1, p, 2) // p is asked only for 1 and 2
	require.NotNil(t, pickAt(pool, 1))
	require.NotNil(t, pickAt(pool, 2))
	pool.SetPeerHeight(q, 4)
	for h := int64(3); h <= 4; h++ {
		require.NotNil(t, pickAt(pool, h))
		pool.AddBlock(q, blockAt(h), 10)
		require.NotNil(t, pool.requesters[h].getBlock())
	}

	// p times out. The pool is not running, so the report is dropped.
	pool.peers[p].onTimeout()

	require.NotContains(t, pool.peers, p)
	for h := int64(1); h <= 2; h++ {
		require.Len(t, pool.requesters[h].redoCh, 1, "height %d asked again", h)
	}
}

// Before a first block is popped, each height made claims an even share of the
// budget, so the window holds no more heights than the budget does at that
// share.
func TestHeightsBeforeFirstPopClaimEvenShare(t *testing.T) {
	t.Parallel()

	pool := NewBlockPool(1, make(chan BlockRequest, 1), make(chan peerError, 1))
	share := pool.unseenCost
	require.Equal(t, int64(maxBlockBytes/maxTotalRequesters), share)
	pool.maxBytes = 3 * share
	pool.SetPeerHeight("peer", 4)
	require.True(t, makeTo(pool, 3))
	require.False(t, pool.makeNextRequester(), "made past the budget at an even share")
}

// Sync completes while peer answers the two heights verified next honestly and
// every other one with a block past the budget, which is turned away, holding
// within the budget plus the two verified next all along.
func TestSyncCompletesPastPeerOverBudget(t *testing.T) {
	t.Parallel()

	const (
		budget = 64 << 10
		top    = 100
	)
	requestsCh := make(chan BlockRequest, maxTotalRequesters)
	errorsCh := make(chan peerError, 1000)
	pool := NewBlockPool(1, requestsCh, errorsCh)
	pool.maxBytes = budget
	require.NoError(t, pool.Start())
	t.Cleanup(func() { pool.Stop() })

	const peer, other = p2pTypes.ID("peer"), p2pTypes.ID("other")
	unverified := blockResponseWith(1, 1<<12, 0, nil)
	serve(pool, requestsCh, errorsCh, func(req BlockRequest) {
		if height, _, _ := pool.GetStatus(); req.PeerID == peer && req.Height > height+1 {
			block := decodeBlock(unverified)
			block.Height = req.Height
			pool.AddBlock(peer, block, len(unverified))
			return
		}
		pool.AddBlock(req.PeerID, blockAt(req.Height), 100)
	})
	pool.SetPeerHeight(peer, top)
	pool.SetPeerHeight(other, top)

	maxCost := decodedBytes(decodeBlock(unverified), len(unverified))
	require.Eventually(t, func() bool {
		assert.LessOrEqual(t, storedBytes(pool), budget+2*maxCost)
		first, second := pool.PeekTwoBlocks()
		if first == nil || second == nil {
			return false
		}
		// What poolRoutine does when a commit does not verify, here for the
		// block from peer alone, so other stays in the pool.
		for _, block := range []*types.Block{first, second} {
			if block.NumTxs > 0 { // only peer's blocks carry txs
				pool.RedoRequest(block)
				return false
			}
		}
		pool.PopRequest()
		height, _, _ := pool.GetStatus()
		return height == top
	}, 20*time.Second, time.Millisecond)
}

// Committed blocks larger than the budget all sync, each stored once it is
// verified next.
func TestFastSyncCommittedBlocksPastBudget(t *testing.T) {
	// Not parallel: it writes the package config.
	const (
		maxBlockHeight = int64(8)
		txSize         = 75_000 // two per block
	)
	source, syncer := startBigBlockSync(t, "blockchain_reactor_block_bytes_test", maxBlockHeight, txSize, func(syncer *BlockchainReactor) {
		syncer.pool.maxBytes = txSize // under one block
	})

	// The pool applies a block once it holds the next one, and IsCaughtUp
	// may switch to consensus at maxBlockHeight-1 before applying it.
	// ApplyBlock checks each block's AppHash against the syncer's state.
	require.Eventually(t, func() bool {
		return syncer.store.Height() >= maxBlockHeight-2
	}, 30*time.Second, 50*time.Millisecond, "sync stalled")
	for h := int64(1); h <= syncer.store.Height(); h++ {
		require.Equal(t, source.store.LoadBlockMeta(h).BlockID, syncer.store.LoadBlockMeta(h).BlockID, "height %d", h)
	}
}
