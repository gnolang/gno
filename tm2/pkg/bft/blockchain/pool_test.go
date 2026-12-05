package blockchain

import (
	"fmt"
	"sync"
	"testing"
	"time"

	p2pTypes "github.com/gnolang/gno/tm2/pkg/p2p/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/random"
)

type testPeer struct {
	id        p2pTypes.ID
	height    int64
	inputChan chan inputData // make sure each peer's data is sequential
}

type inputData struct {
	t       *testing.T
	pool    *BlockPool
	request BlockRequest
	errs    chan<- peerError
}

func (p testPeer) runInputRoutine() {
	go func() {
		for input := range p.inputChan {
			p.simulateInput(input)
		}
	}()
}

// Request desired, pretend like we got the block immediately.
func (p testPeer) simulateInput(input inputData) {
	block := &types.Block{Header: types.Header{Height: input.request.Height}}
	if err := input.pool.AddBlock(input.request.PeerID, block, 123); err != nil {
		input.errs <- peerError{err, input.request.PeerID}
	}
	// TODO: uncommenting this creates a race which is detected by: https://github.com/golang/go/blob/2bd767b1022dd3254bcec469f0ee164024726486/src/testing/testing.go#L854-L856
	// see: https://github.com/tendermint/tendermint/issues/3390#issue-418379890
	// input.t.Logf("Added block from peer %v (height: %v)", input.request.PeerID, input.request.Height)
}

type testPeers map[p2pTypes.ID]testPeer

func (ps testPeers) start() {
	for _, v := range ps {
		v.runInputRoutine()
	}
}

func (ps testPeers) stop() {
	for _, v := range ps {
		close(v.inputChan)
	}
}

func makePeers(numPeers int, minHeight, maxHeight int64) testPeers {
	peers := make(testPeers, numPeers)
	for range numPeers {
		peerID := p2pTypes.ID(random.RandStr(12))
		height := minHeight + random.RandInt63n(maxHeight-minHeight)
		peers[peerID] = testPeer{peerID, height, make(chan inputData, 10)}
	}
	return peers
}

func TestBlockPoolBasic(t *testing.T) {
	t.Parallel()

	start := int64(42)
	peers := makePeers(10, start+1, 1000)
	errorsCh := make(chan peerError, 1000)
	requestsCh := make(chan BlockRequest, 1000)
	pool := NewBlockPool(start, requestsCh, errorsCh)
	pool.SetLogger(log.NewNoopLogger())

	err := pool.Start()
	if err != nil {
		t.Error(err)
	}

	defer pool.Stop()

	peers.start()
	defer peers.stop()

	// Introduce each peer.
	go func() {
		for _, peer := range peers {
			pool.SetPeerHeight(peer.id, peer.height)
		}
	}()

	// Start a goroutine to pull blocks
	go func() {
		for {
			if !pool.IsRunning() {
				return
			}
			first, second := pool.PeekTwoBlocks()
			if first != nil && second != nil {
				pool.PopRequest()
			} else {
				time.Sleep(1 * time.Second)
			}
		}
	}()

	// Pull from channels
	deadline := time.After(30 * time.Second)
	for {
		select {
		case err := <-errorsCh:
			t.Error(err)
		case request := <-requestsCh:
			t.Logf("Pulled new BlockRequest %v", request)
			if request.Height == 300 {
				return // Done!
			}

			peers[request.PeerID].inputChan <- inputData{t, pool, request, errorsCh}
		case <-deadline:
			t.Fatal("no request for block 300 within 30s")
		}
	}
}

func TestBlockPoolTimeout(t *testing.T) {
	t.Parallel()

	start := int64(42)
	peers := makePeers(10, start+1, 1000)
	errorsCh := make(chan peerError, 1000)
	requestsCh := make(chan BlockRequest, 1000)
	pool := NewBlockPool(start, requestsCh, errorsCh)
	pool.SetLogger(log.NewTestingLogger(t))
	pool.peerTimeout = 2 * time.Second // the peers never answer
	err := pool.Start()
	if err != nil {
		t.Error(err)
	}
	defer pool.Stop()

	for _, peer := range peers {
		t.Logf("Peer %v", peer.id)
	}

	// Introduce each peer.
	go func() {
		for _, peer := range peers {
			pool.SetPeerHeight(peer.id, peer.height)
		}
	}()

	// Start a goroutine to pull blocks
	go func() {
		for {
			if !pool.IsRunning() {
				return
			}
			first, second := pool.PeekTwoBlocks()
			if first != nil && second != nil {
				pool.PopRequest()
			} else {
				time.Sleep(1 * time.Second)
			}
		}
	}()

	// Pull from channels
	counter := 0
	timedOut := map[p2pTypes.ID]struct{}{}
	deadline := time.After(30 * time.Second)
	for {
		select {
		case err := <-errorsCh:
			t.Log(err)
			// consider error to be always timeout here
			if _, ok := timedOut[err.peerID]; !ok {
				counter++
				if counter == len(peers) {
					return // Done!
				}
			}
		case request := <-requestsCh:
			t.Logf("Pulled new BlockRequest %+v", request)
		case <-deadline:
			t.Fatalf("%d of %d peers timed out within 30s", counter, len(peers))
		}
	}
}

func TestBlockPoolRemovePeer(t *testing.T) {
	t.Parallel()

	peers := make(testPeers, 10)
	for i := range 10 {
		peerID := p2pTypes.ID(fmt.Sprintf("%d", i+1))
		height := int64(i + 1)
		peers[peerID] = testPeer{peerID, height, make(chan inputData)}
	}
	requestsCh := make(chan BlockRequest)
	errorsCh := make(chan peerError)

	pool := NewBlockPool(1, requestsCh, errorsCh)
	pool.SetLogger(log.NewTestingLogger(t))
	err := pool.Start()
	require.NoError(t, err)
	defer pool.Stop()

	// add peers
	for peerID, peer := range peers {
		pool.SetPeerHeight(peerID, peer.height)
	}
	assert.EqualValues(t, 10, pool.MaxPeerHeight())

	// remove not-existing peer
	assert.NotPanics(t, func() { pool.RemovePeer(p2pTypes.ID("Superman")) })

	// remove peer with biggest height
	pool.RemovePeer(p2pTypes.ID("10"))
	assert.EqualValues(t, 9, pool.MaxPeerHeight())

	// remove all peers
	for peerID := range peers {
		pool.RemovePeer(peerID)
	}

	assert.EqualValues(t, 0, pool.MaxPeerHeight())
}

func TestBlockPoolSetPeerHeightDecrease(t *testing.T) {
	t.Parallel()

	requestsCh := make(chan BlockRequest)
	errorsCh := make(chan peerError)

	pool := NewBlockPool(1, requestsCh, errorsCh)
	pool.SetLogger(log.NewTestingLogger(t))
	err := pool.Start()
	require.NoError(t, err)
	defer pool.Stop()

	peerA := p2pTypes.ID("peerA")
	peerB := p2pTypes.ID("peerB")

	pool.SetPeerHeight(peerA, 1000)
	pool.SetPeerHeight(peerB, 500)
	assert.EqualValues(t, 1000, pool.MaxPeerHeight())

	// peerA lowers its height; max must be recalculated from peerB
	pool.SetPeerHeight(peerA, 10)
	assert.EqualValues(t, 500, pool.MaxPeerHeight())
}

func TestBlockPoolMaxHeightPoisonAttack(t *testing.T) {
	t.Parallel()

	requestsCh := make(chan BlockRequest)
	errorsCh := make(chan peerError)

	pool := NewBlockPool(1, requestsCh, errorsCh)
	pool.SetLogger(log.NewTestingLogger(t))
	err := pool.Start()
	require.NoError(t, err)
	defer pool.Stop()

	honest := p2pTypes.ID("honest")
	attacker := p2pTypes.ID("attacker")

	pool.SetPeerHeight(honest, 50)
	pool.SetPeerHeight(attacker, 10_000_000)
	assert.EqualValues(t, 10_000_000, pool.MaxPeerHeight())

	// attacker "corrects" to a real height — max must drop to honest peer's height
	pool.SetPeerHeight(attacker, 1)
	assert.EqualValues(t, 50, pool.MaxPeerHeight())

	// removing the attacker should leave max unchanged
	pool.RemovePeer(attacker)
	assert.EqualValues(t, 50, pool.MaxPeerHeight())
}

func TestBlockPoolSetPeerHeightDecreaseNoOvercorrect(t *testing.T) {
	t.Parallel()

	requestsCh := make(chan BlockRequest)
	errorsCh := make(chan peerError)

	pool := NewBlockPool(1, requestsCh, errorsCh)
	pool.SetLogger(log.NewTestingLogger(t))
	err := pool.Start()
	require.NoError(t, err)
	defer pool.Stop()

	peerA := p2pTypes.ID("peerA")
	peerB := p2pTypes.ID("peerB")

	pool.SetPeerHeight(peerA, 100)
	pool.SetPeerHeight(peerB, 80)
	assert.EqualValues(t, 100, pool.MaxPeerHeight())

	// peerB lowers its height, but peerB was not the max — max must stay at 100
	pool.SetPeerHeight(peerB, 70)
	assert.EqualValues(t, 100, pool.MaxPeerHeight())
}

// startPool starts a pool at height 1, stopped when the test ends, and
// returns it with the channel it sends block requests on.
func startPool(t *testing.T) (*BlockPool, chan BlockRequest) {
	t.Helper()
	requestsCh := make(chan BlockRequest, 1000)
	errorsCh := make(chan peerError, 1000)
	pool := NewBlockPool(1, requestsCh, errorsCh)
	pool.SetLogger(log.NewTestingLogger(t))
	require.NoError(t, pool.Start())
	t.Cleanup(func() { pool.Stop() })
	return pool, requestsCh
}

// waitAssigned waits until the request for height is sent to peer.
func waitAssigned(t *testing.T, pool *BlockPool, height int64, peer p2pTypes.ID) {
	t.Helper()
	require.Eventually(t, func() bool {
		pool.mtx.Lock()
		defer pool.mtx.Unlock()
		r := pool.requesters[height]
		return r != nil && r.getPeerID() == peer
	}, 5*time.Second, time.Millisecond, "height %d was never asked of %s", height, peer)
}

// getPeerID returns the ID of the peer the request is sent to, or "".
func (bpr *bpRequester) getPeerID() p2pTypes.ID {
	if peer := bpr.getPeer(); peer != nil {
		return peer.id
	}
	return ""
}

// hasPeer reports whether the pool counts id among its peers.
func hasPeer(pool *BlockPool, id p2pTypes.ID) bool {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()
	return pool.peers[id] != nil
}

// TestBlockPoolRedoRequestBlamesSender covers the peer RedoRequest removes for a
// rejected block: its sender while connected, and never a peer asked since.
func TestBlockPoolRedoRequestBlamesSender(t *testing.T) {
	t.Parallel()

	const sender, other = p2pTypes.ID("sender"), p2pTypes.ID("other")
	// startWithPair starts a pool, has the sender answer heights 1 and 2, peeks
	// both blocks, then adds other and returns the block at height 1.
	startWithPair := func(t *testing.T) (*BlockPool, *types.Block) {
		t.Helper()
		pool, _ := startPool(t)
		pool.SetPeerHeight(sender, 3)
		waitAssigned(t, pool, 1, sender)
		waitAssigned(t, pool, 2, sender)
		pool.AddBlock(sender, &types.Block{Header: types.Header{Height: 1}}, 100)
		pool.AddBlock(sender, &types.Block{Header: types.Header{Height: 2}}, 100)
		first, second := pool.PeekTwoBlocks()
		require.NotNil(t, first)
		require.NotNil(t, second)
		pool.SetPeerHeight(other, 3)
		return pool, first
	}

	t.Run("the sender is connected", func(t *testing.T) {
		t.Parallel()
		pool, first := startWithPair(t)

		assert.Equal(t, sender, pool.RedoRequest(first))
		assert.False(t, hasPeer(pool, sender))
		waitAssigned(t, pool, 1, other)
	})

	t.Run("the sender left and another peer was asked", func(t *testing.T) {
		t.Parallel()
		pool, first := startWithPair(t)
		pool.RemovePeer(sender)
		waitAssigned(t, pool, 1, other)

		assert.Empty(t, pool.RedoRequest(first))
		assert.True(t, hasPeer(pool, other))
	})

	t.Run("another peer already sent the replacement", func(t *testing.T) {
		t.Parallel()
		pool, first := startWithPair(t)
		pool.RemovePeer(sender)
		waitAssigned(t, pool, 1, other)
		replacement := &types.Block{Header: types.Header{Height: 1}}
		pool.AddBlock(other, replacement, 100)

		assert.Empty(t, pool.RedoRequest(first))
		assert.True(t, hasPeer(pool, other))
		got, _ := pool.PeekTwoBlocks()
		assert.Same(t, replacement, got, "the replacement block must stay for the next check")
	})
}

// TestBlockPoolRedoRequestSenderBackBeforeRedo covers a rejected block whose
// sender was removed and is back under its ID before the requester's routine
// ran the redo: the new entry sent nothing, so RedoRequest blames nobody.
func TestBlockPoolRedoRequestSenderBackBeforeRedo(t *testing.T) {
	t.Parallel()

	const sender = p2pTypes.ID("sender")
	// The pool is not started, so each requester's routine returns at once and
	// the redo stays queued.
	pool := NewBlockPool(1, make(chan BlockRequest, 1), make(chan peerError, 1))
	pool.SetPeerHeight(sender, 3)
	for range 3 {
		require.True(t, pool.makeNextRequester())
	}
	for h := int64(1); h <= 2; h++ {
		require.NotNil(t, pool.pickIncrAvailablePeer(pool.requesters[h]))
		require.NoError(t, pool.AddBlock(sender, &types.Block{Header: types.Header{Height: h}}, 100))
	}
	first, _ := pool.PeekTwoBlocks()

	pool.RemovePeer(sender)
	pool.SetPeerHeight(sender, 3)
	asked := pool.requesters[3]
	require.NotNil(t, pool.pickIncrAvailablePeer(asked))

	assert.Empty(t, pool.RedoRequest(first))
	assert.True(t, hasPeer(pool, sender), "the new entry sent nothing wrong")
	assert.Empty(t, asked.redoCh, "the request sent to the new entry must stay")
}

// TestBlockPoolMakeNextRequesterFalseAboveMaxPeerHeight covers
// makeNextRequester returning false once every height up to maxPeerHeight has
// a requester, the case makeRequestersRoutine sleeps on.
func TestBlockPoolMakeNextRequesterFalseAboveMaxPeerHeight(t *testing.T) {
	t.Parallel()

	requestsCh := make(chan BlockRequest, 1000)
	errorsCh := make(chan peerError)
	pool := NewBlockPool(1, requestsCh, errorsCh)
	pool.SetLogger(log.NewTestingLogger(t))

	pool.SetPeerHeight(p2pTypes.ID("peer"), 3)

	require.True(t, pool.makeNextRequester(), "height 1 has no requester yet")
	require.True(t, pool.makeNextRequester(), "height 2 has no requester yet")
	require.True(t, pool.makeNextRequester(), "height 3 has no requester yet")
	require.False(t, pool.makeNextRequester(), "every height up to the claim already has a requester")
}

// TestBlockPoolIdleRoutineDropsTimedOutPeer covers the requesters routine
// checking its peers while it has no requester to make.
func TestBlockPoolIdleRoutineDropsTimedOutPeer(t *testing.T) {
	t.Parallel()

	requestsCh := make(chan BlockRequest, 1000)
	errorsCh := make(chan peerError, 1000)
	pool := NewBlockPool(1, requestsCh, errorsCh)
	pool.SetLogger(log.NewTestingLogger(t))
	pool.peerTimeout = 100 * time.Millisecond // down from 15s, so the silent peer times out within the test
	require.NoError(t, pool.Start())
	t.Cleanup(func() { pool.Stop() })

	pool.SetPeerHeight(p2pTypes.ID("peer"), 3)

	// Heights 1 to 3 go to the peer, then nothing is left to request, and the
	// peer times out with its three requests pending.
	require.Eventually(t, func() bool { return !hasPeer(pool, "peer") },
		5*time.Second, 10*time.Millisecond, "the routine must drop the timed-out peer while it has nothing to request")
}

// TestBlockPoolRequestersStopAtMaxTotal covers the requesters routine
// stopping at maxTotalRequesters while blocks arrive and none is popped.
func TestBlockPoolRequestersStopAtMaxTotal(t *testing.T) {
	t.Parallel()

	pool, requestsCh := startPool(t)
	pool.SetPeerHeight(p2pTypes.ID("peer"), 10_000)

	// The peer answers every request, so no request stays pending and only
	// the requester count can stop the routine.
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		for {
			select {
			case <-done:
				return
			case request := <-requestsCh:
				testPeer{}.simulateInput(inputData{t: t, pool: pool, request: request})
			}
		}
	}()

	requesters := func() int {
		_, _, lenRequesters := pool.GetStatus()
		return lenRequesters
	}
	require.Eventually(t, func() bool { return requesters() >= maxTotalRequesters },
		10*time.Second, 10*time.Millisecond)
	time.Sleep(100 * time.Millisecond) // time for a routine ignoring the cap to make one more requester
	require.Equal(t, maxTotalRequesters, requesters())
}

// TestBlockPoolRedoAroundPopKeepsPending covers a peer dropping after it sent
// the block at pool.height, with its requester's redo run before, after or
// concurrently with the pop: the pending count stays what the remaining
// requesters wait on.
func TestBlockPoolRedoAroundPopKeepsPending(t *testing.T) {
	t.Parallel()

	const sender = p2pTypes.ID("sender")
	// setup leaves the requester at height 1 holding sender's block, sender
	// dropped. The pool is not started, so each requester's routine returns
	// immediately and the test runs the redo itself.
	setup := func(t *testing.T) (*BlockPool, *bpRequester) {
		t.Helper()
		pool := NewBlockPool(1, make(chan BlockRequest, 1), make(chan peerError, 1))
		pool.SetPeerHeight(sender, 1)
		pool.makeNextRequester()
		r := pool.requesters[1]
		require.NotNil(t, r)
		require.NotNil(t, pool.pickIncrAvailablePeer(r))
		pool.AddBlock(sender, &types.Block{Header: types.Header{Height: 1}}, 100)
		pool.RemovePeer(sender)
		return pool, r
	}
	pending := func(pool *BlockPool) int32 {
		_, n, _ := pool.GetStatus()
		return n
	}

	t.Run("pop first", func(t *testing.T) {
		t.Parallel()
		pool, r := setup(t)
		pool.PopRequest()
		r.reset()
		assert.Zero(t, pending(pool), "a popped requester counts nothing pending")
	})

	t.Run("redo first", func(t *testing.T) {
		t.Parallel()
		pool, r := setup(t)
		r.reset()
		require.EqualValues(t, 1, pending(pool), "the redone height waits on a block again")
		pool.PopRequest()
		assert.Zero(t, pending(pool))
	})

	// The requestRoutine and the reactor run the two on their own goroutines.
	t.Run("concurrently", func(t *testing.T) {
		t.Parallel()
		for range 3000 {
			pool, r := setup(t)
			var wg sync.WaitGroup
			wg.Go(pool.PopRequest)
			wg.Go(r.reset)
			wg.Wait()
			require.Zero(t, pending(pool))
		}
	})
}

// TestBlockPoolRedoAcrossReconnect covers a peer removed twice under one ID,
// as RedoRequest and then the switch remove it, then back under that ID and
// removed again before the requester's routine resets: only the entry the
// request was sent to redoes it, so the request sent next stays, and so does
// its count.
func TestBlockPoolRedoAcrossReconnect(t *testing.T) {
	t.Parallel()

	const peerID = p2pTypes.ID("peer")
	// The pool is not started, so the requester's routine returns at once and
	// the test plays its part.
	pool := NewBlockPool(1, make(chan BlockRequest, 1), make(chan peerError, 1))
	pool.SetPeerHeight(peerID, 2)
	require.True(t, pool.makeNextRequester())
	require.True(t, pool.makeNextRequester())
	r, idle := pool.requesters[1], pool.requesters[2]
	first := pool.pickIncrAvailablePeer(r)
	require.NotNil(t, first)

	// The routine reads the first removal's redo, and the removals below land
	// before it resets.
	pool.RemovePeer(peerID)
	require.Len(t, r.redoCh, 1)
	<-r.redoCh
	pool.RemovePeer(peerID)
	assert.Empty(t, r.redoCh, "a removal finding no entry must redo nothing")
	pool.SetPeerHeight(peerID, 2)
	pool.RemovePeer(peerID)
	assert.Empty(t, r.redoCh, "removing an entry the request was never sent to must not redo it")
	assert.Empty(t, idle.redoCh, "a requester asking no peer must get no redo")
	r.reset()

	// The peer reconnects under its ID and is asked again.
	pool.SetPeerHeight(peerID, 2)
	second := pool.pickIncrAvailablePeer(r)
	require.NotNil(t, second)
	require.NotSame(t, first, second)

	assert.Same(t, second, r.getPeer())
	assert.EqualValues(t, 1, second.numPending)
}
