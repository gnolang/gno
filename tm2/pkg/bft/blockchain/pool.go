package blockchain

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/flow"
	"github.com/gnolang/gno/tm2/pkg/log"
	p2pTypes "github.com/gnolang/gno/tm2/pkg/p2p/types"
	"github.com/gnolang/gno/tm2/pkg/service"
)

/*
eg, L = latency = 0.1s
	P = num peers = 10
	FN = num full nodes
	BS = 1kB block size
	CB = 1 Mbit/s = 128 kB/s
	CB/P = 12.8 kB
	B/S = CB/P/BS = 12.8 blocks/s

	12.8 * 0.1 = 1.28 blocks on conn
*/

const (
	requestIntervalMS         = 2
	maxTotalRequesters        = 600
	maxPendingRequests        = maxTotalRequesters
	maxPendingRequestsPerPeer = 20

	// Minimum recv rate to ensure we're receiving blocks from a peer fast
	// enough. If a peer is not sending us data at at least that rate, we
	// consider them to have timedout and we disconnect.
	//
	// Assuming a DSL connection (not a good choice) 128 Kbps (upload) ~ 15 KB/s,
	// sending data across atlantic ~ 7.5 KB/s.
	minRecvRate = 7680

	// maxBlockBytes caps the memory of the unverified blocks the pool holds,
	// plus what its requests in flight reserve. The two heights verified next
	// are stored past it.
	maxBlockBytes = 512 << 20 // 512 MiB
)

// peerTimeout is how long a peer with pending requests may go without
// sending a block before the pool drops it.
const peerTimeout = 15 * time.Second

/*
	Peers self report their heights when we join the block pool.
	Starting from our latest pool.height, we request blocks
	in sequence from peers that reported higher heights than ours.
	Every so often we ask peers what height they're on so we can keep going.

	Requests are continuously made for blocks of higher heights until
	the limit is reached. If most of the requests have no available peers, and we
	are not at peer limits, we can probably switch to consensus reactor
*/

// BlockPool keeps track of the fast sync peers, block requests and block responses.
type BlockPool struct {
	service.BaseService
	startTime time.Time

	mtx sync.Mutex
	// block requests
	requesters map[int64]*bpRequester
	height     int64 // the lowest key in requesters.
	// peers
	peers         map[p2pTypes.ID]*bpPeer
	maxPeerHeight int64 // the biggest reported height

	// atomic
	numPending atomic.Int32 // number of requests pending assignment or block response

	maxBytes int64 // maxBlockBytes, lowered by tests before Start

	// guarded by mtx
	// claimed is the room the heights from pool.height up claim, each from
	// when its requester is made until its block is popped: the cost of its
	// stored block, else the room for the block it expects.
	claimed int64
	// wanted is the room the heights waiting for it need beyond their claims,
	// each since a block too large for its claim was turned away.
	wanted int64
	// unseenCost is what a height claims when its requester is made. It starts
	// at an even share of maxBlockBytes, and each pop of a block, which a commit
	// verified, sets it to a quarter over that block's cost or decays it by an
	// eighth, whichever is larger.
	unseenCost int64

	requestsCh chan<- BlockRequest
	errorsCh   chan<- peerError

	peerTimeout time.Duration // peerTimeout, unless a test sets it before Start
}

// NewBlockPool returns a new BlockPool with the height equal to start. Block
// requests and errors will be sent to requestsCh and errorsCh accordingly.
func NewBlockPool(start int64, requestsCh chan<- BlockRequest, errorsCh chan<- peerError) *BlockPool {
	bp := &BlockPool{
		peers: make(map[p2pTypes.ID]*bpPeer),

		requesters: make(map[int64]*bpRequester),
		height:     start,
		maxBytes:   maxBlockBytes,
		unseenCost: maxBlockBytes / maxTotalRequesters,

		requestsCh: requestsCh,
		errorsCh:   errorsCh,

		peerTimeout: peerTimeout,
	}
	bp.BaseService = *service.NewBaseService(nil, "BlockPool", bp)
	return bp
}

// OnStart implements service.Service by spawning requesters routine and recording
// pool's start time.
func (pool *BlockPool) OnStart() error {
	go pool.makeRequestersRoutine()
	pool.startTime = time.Now()
	return nil
}

// spawns requesters as needed
func (pool *BlockPool) makeRequestersRoutine() {
	for pool.IsRunning() {
		_, numPending, lenRequesters := pool.GetStatus()
		// Unless a requester was made, sleep and check for timed-out peers:
		// at either cap, and when makeNextRequester has nothing to make
		// because every height up to maxPeerHeight has a requester, no peer
		// has reported a height yet, or the budget has no room for the next.
		// Looping straight back there spins.
		belowCaps := numPending < maxPendingRequests && lenRequesters < maxTotalRequesters
		if belowCaps && pool.makeNextRequester() {
			continue
		}
		time.Sleep(requestIntervalMS * time.Millisecond)
		pool.removeTimedoutPeers()
	}
}

func (pool *BlockPool) removeTimedoutPeers() {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()

	for _, peer := range pool.peers {
		if !peer.didTimeout && peer.numPending > 0 {
			curRate := peer.recvMonitor.Status().CurRate
			// curRate can be 0 on start
			if curRate != 0 && curRate < minRecvRate {
				err := errors.New("peer is not sending us data fast enough")
				pool.sendError(err, peer.id)
				pool.Logger.Error("SendTimeout", "peer", peer.id,
					"reason", err,
					"curRate", fmt.Sprintf("%d KB/s", curRate/1024),
					"minRate", fmt.Sprintf("%d KB/s", minRecvRate/1024))
				peer.didTimeout = true
			}
		}
		if peer.didTimeout {
			pool.removePeer(peer.id)
		}
	}
}

// GetStatus returns pool's height, numPending requests and the number of
// requesters.
func (pool *BlockPool) GetStatus() (height int64, numPending int32, lenRequesters int) {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()

	return pool.height, pool.numPending.Load(), len(pool.requesters)
}

// IsCaughtUp returns true if this node is caught up, false - otherwise.
// TODO: relax conditions, prevent abuse.
func (pool *BlockPool) IsCaughtUp() bool {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()

	// Need at least 1 peer to be considered caught up.
	if len(pool.peers) == 0 {
		pool.Logger.Debug("Blockpool has no peers")
		return false
	}

	// Some conditions to determine if we're caught up.
	// Ensures we've either received a block or waited some amount of time,
	// and that we're synced to the highest known height.
	// Note we use maxPeerHeight - 1 because to sync block H requires block H+1
	// to verify the LastCommit.
	receivedBlockOrTimedOut := pool.height > 0 || time.Since(pool.startTime) > 5*time.Second
	ourChainIsLongestAmongPeers := pool.maxPeerHeight == 0 || pool.height >= (pool.maxPeerHeight-1)
	isCaughtUp := receivedBlockOrTimedOut && ourChainIsLongestAmongPeers
	return isCaughtUp
}

// PeekTwoBlocks returns blocks at pool.height and pool.height+1.
// We need to see the second block's Commit to validate the first block.
// So we peek two blocks at a time.
// The caller will verify the commit.
func (pool *BlockPool) PeekTwoBlocks() (first *types.Block, second *types.Block) {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()

	if r := pool.requesters[pool.height]; r != nil {
		first = r.getBlock()
	}
	if r := pool.requesters[pool.height+1]; r != nil {
		second = r.getBlock()
	}
	return
}

// PopRequest pops the first block at pool.height.
// It must have been validated by 'second'.Commit from PeekTwoBlocks().
func (pool *BlockPool) PopRequest() {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()

	if r := pool.requesters[pool.height]; r != nil {
		/*  The block can disappear at any time, due to removePeer().
		if r := pool.requesters[pool.height]; r == nil || r.block == nil {
			PanicSanity("PopRequest() requires a valid block")
		}
		*/
		// A requester popped before its block arrived, its request redone after
		// the block it held was verified, gives back what it counted as pending.
		r.mtx.Lock()
		block, peer := r.block, r.peer
		if block != nil {
			pool.unseenCost = max(r.claim+r.claim/4, pool.unseenCost-pool.unseenCost/8)
		}
		r.mtx.Unlock()
		pool.release(r)
		if block == nil {
			pool.releasePending(peer, 0)
			if peer != nil {
				peer.late[pool.height] = struct{}{}
			}
		}
		r.Stop()
		delete(pool.requesters, pool.height)
		pool.height++
		pool.grant()
	} else {
		panic(fmt.Sprintf("Expected requester to pop, got nothing at height %v", pool.height))
	}
}

// RedoRequest removes the peer that sent the rejected block, one of the two
// PeekTwoBlocks returned, so every height asked of that peer is asked again,
// and returns its ID. It returns "" when the pool no longer holds that block:
// its sender was removed already, and the peer asked for the height since did
// not send it.
func (pool *BlockPool) RedoRequest(rejected *types.Block) p2pTypes.ID {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()

	peerID := pool.requesters[rejected.Height].senderOf(rejected)
	if peerID != p2pTypes.ID("") {
		// RemovePeer will redo all requesters associated with this peer.
		pool.removePeer(peerID)
	}
	return peerID
}

// IsWaitingOn reports whether the pool is waiting on at least one block from
// peerID.
func (pool *BlockPool) IsWaitingOn(peerID p2pTypes.ID) bool {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()

	peer := pool.peers[peerID]
	return pool.IsRunning() && peer != nil && peer.numPending > 0
}

// AddBlock validates that the block comes from the peer it was expected from and calls the requester to store it.
// It returns why it refused the block, for the caller to stop the connection
// that sent it: a report by peer ID can reach a new connection holding that ID.
// TODO: ensure that blocks come in order for each peer.
func (pool *BlockPool) AddBlock(peerID p2pTypes.ID, block *types.Block, blockSize int) error {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()

	requester := pool.requesters[block.Height]
	if requester == nil {
		pool.Logger.Warn("peer sent us a block we didn't expect", "peer", peerID, "curHeight", pool.height, "blockHeight", block.Height)
		// A height from pool.height up gets its requester before any peer is
		// asked for it and keeps it until popped, so the one honest block no
		// requester holds is the answer of a peer re-asked for a height popped
		// before that answer arrived.
		if peer := pool.peers[peerID]; peer != nil {
			if _, ok := peer.late[block.Height]; ok {
				delete(peer.late, block.Height)
				return nil
			}
		}
		return errors.New("peer sent us a block we didn't ask it for")
	}

	peer, stored := requester.setBlock(block, peerID, decodedBytes(block, blockSize))
	switch {
	case peer == nil:
		pool.Logger.Warn("invalid peer", "peer", peerID, "blockHeight", block.Height)
		return errors.New("invalid peer")
	case stored:
		pool.releasePending(peer, blockSize)
	default:
		// The peer answered, so its count goes back, while the request stays
		// pending until it is asked again.
		pool.Logger.Debug("No room for a block above the ones verified next, asking again later",
			"peer", peerID, "blockHeight", block.Height, "bytes", blockSize)
		pool.releasePeerPending(peer, blockSize)
	}
	return nil
}

// decodedBytes returns at least the memory block holds once decoded from
// wireSize bytes: those bytes, its Block and Commit, and what each tx and
// precommit slot adds.
func decodedBytes(block *types.Block, wireSize int) int64 {
	// The heap rounds each tx and vote up to its size class, adding at most a
	// quarter and allocRounding bytes.
	const allocRounding = 16
	size := int64(unsafe.Sizeof(types.Block{}) + unsafe.Sizeof(types.Commit{}))
	size += int64(wireSize) + int64(wireSize)/4
	size += int64(cap(block.Data.Txs)) * int64(unsafe.Sizeof(types.Tx(nil))+allocRounding)
	if block.LastCommit != nil {
		size += int64(cap(block.LastCommit.Precommits)) * int64(unsafe.Sizeof(&types.CommitSig{})+unsafe.Sizeof(types.CommitSig{})+allocRounding)
	}
	return size
}

// hasRoom reports whether size more bytes fit the budget beside the room the
// heights claim. The caller holds pool.mtx.
func (pool *BlockPool) hasRoom(size int64) bool {
	return pool.claimed+size <= pool.maxBytes
}

// release gives back the room r's height claims and still wants. The caller
// holds pool.mtx.
func (pool *BlockPool) release(r *bpRequester) {
	pool.claimed -= r.claim
	pool.wanted -= max(r.turnedAwayCost-r.claim, 0)
	r.claim, r.turnedAwayCost = 0, 0
}

// grant gives the heights waiting for room what they need, lowest first, and
// stops at the first that does not fit, so no height is asked before one below
// it. The two heights verified next get it whatever the budget. The caller
// holds pool.mtx.
func (pool *BlockPool) grant() {
	for h := pool.height; pool.wanted > 0 && h < pool.height+pool.requestersLen(); h++ {
		r := pool.requesters[h]
		extra := r.turnedAwayCost - r.claim
		if extra <= 0 {
			continue
		}
		if !pool.isNextToVerify(h) && !pool.hasRoom(extra) {
			return
		}
		pool.claimed += extra
		pool.wanted -= extra
		r.claim = r.turnedAwayCost
		select {
		case r.roomCh <- struct{}{}:
		default:
		}
	}
}

// wantedBelow returns the room the heights below height that wait for room
// need beyond their claims. The caller holds pool.mtx.
func (pool *BlockPool) wantedBelow(height int64) int64 {
	var want int64
	for h := pool.height; want < pool.wanted && h < height; h++ {
		r := pool.requesters[h]
		want += max(r.turnedAwayCost-r.claim, 0)
	}
	return want
}

// waitsForRoom reports whether bpr's height waits for the room its block needs
// before it is asked again.
func (pool *BlockPool) waitsForRoom(bpr *bpRequester) bool {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()
	return bpr.turnedAwayCost > bpr.claim
}

// isNextToVerify reports whether height is one of the two the pool verifies
// next: pool.height, and pool.height+1 whose commit verifies it.
func (pool *BlockPool) isNextToVerify(height int64) bool {
	return height <= pool.height+1
}

// MaxPeerHeight returns the highest reported height.
func (pool *BlockPool) MaxPeerHeight() int64 {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()
	return pool.maxPeerHeight
}

// SetPeerHeight sets the peer's alleged blockchain height.
func (pool *BlockPool) SetPeerHeight(peerID p2pTypes.ID, height int64) {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()

	peer := pool.peers[peerID]
	if peer != nil {
		peer.height = height
	} else {
		peer = newBPPeer(pool, peerID, height)
		peer.setLogger(pool.Logger.With("peer", peerID))
		pool.peers[peerID] = peer
	}

	if height > pool.maxPeerHeight {
		pool.maxPeerHeight = height
	} else if height < pool.maxPeerHeight {
		// A peer lowered its height; recalculate in case it held the current maximum.
		pool.updateMaxPeerHeight()
	}
}

// RemovePeer removes the peer with peerID from the pool. If there's no peer
// with peerID, function is a no-op.
func (pool *BlockPool) RemovePeer(peerID p2pTypes.ID) {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()

	pool.removePeer(peerID)
}

func (pool *BlockPool) removePeer(peerID p2pTypes.ID) {
	peer, ok := pool.peers[peerID]
	if !ok {
		return
	}
	// Only requesters still on this entry are redone: one on an earlier entry
	// under the same ID got its redo when that entry was removed.
	for _, requester := range pool.requesters {
		requester.mtx.Lock()
		if requester.peer == peer {
			requester.redo()
		}
		requester.mtx.Unlock()
	}

	if peer.timeout != nil {
		peer.timeout.Stop()
	}

	delete(pool.peers, peerID)

	// Find a new peer with the biggest height and update maxPeerHeight if the
	// peer's height was the biggest.
	if peer.height == pool.maxPeerHeight {
		pool.updateMaxPeerHeight()
	}
}

// If no peers are left, maxPeerHeight is set to 0.
func (pool *BlockPool) updateMaxPeerHeight() {
	var maxVal int64
	for _, peer := range pool.peers {
		if peer.height > maxVal {
			maxVal = peer.height
		}
	}
	pool.maxPeerHeight = maxVal
}

// Pick an available peer with at least bpr's height and assign it to bpr, in
// the lock section a removePeer redoing bpr's request takes, so no removal lands
// between counting the request and assigning it. If no peers are available, or
// bpr's height waits for room, returns nil.
func (pool *BlockPool) pickIncrAvailablePeer(bpr *bpRequester) *bpPeer {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()

	// A requester popped while it waited for this lock would hold a count
	// that no pop gives back.
	if pool.requesters[bpr.height] != bpr {
		return nil
	}
	// A height whose last block was too large for its claim is asked again
	// once grant gives it the room that block needs.
	if bpr.turnedAwayCost > bpr.claim {
		return nil
	}
	for _, peer := range pool.peers {
		if peer.numPending >= maxPendingRequestsPerPeer {
			continue
		}
		if peer.height < bpr.height {
			continue
		}
		peer.incrPending()
		bpr.mtx.Lock()
		bpr.peer = peer
		bpr.mtx.Unlock()
		return peer
	}
	return nil
}

// makeNextRequester adds a requester for the lowest height without one, which
// claims the room of a block not seen yet, and returns true. It returns false
// and adds nothing when that height is above maxPeerHeight, or, above the two
// heights verified next, which are made whatever the budget, when the budget
// lacks that room beyond what the heights waiting for room want: heights get
// room in height order, so no height is asked before one below it.
func (pool *BlockPool) makeNextRequester() bool {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()

	nextHeight := pool.height + pool.requestersLen()
	if nextHeight > pool.maxPeerHeight {
		return false
	}
	if !pool.isNextToVerify(nextHeight) && !pool.hasRoom(pool.unseenCost+pool.wanted) {
		return false
	}

	request := newBPRequester(pool, nextHeight)
	request.claim = pool.unseenCost
	pool.claimed += request.claim

	pool.requesters[nextHeight] = request
	pool.numPending.Add(1)

	err := request.Start()
	if err != nil {
		request.Logger.Error("Error starting request", "err", err)
	}
	return true
}

func (pool *BlockPool) requestersLen() int64 {
	return int64(len(pool.requesters))
}

func (pool *BlockPool) sendRequest(height int64, peerID p2pTypes.ID) {
	if !pool.IsRunning() {
		return
	}
	pool.requestsCh <- BlockRequest{height, peerID}
}

// releasePending gives back one pending request, the peer's share as
// releasePeerPending does.
func (pool *BlockPool) releasePending(peer *bpPeer, recvSize int) {
	pool.numPending.Add(-1)
	pool.releasePeerPending(peer, recvSize)
}

// releasePeerPending gives back the peer's share of a pending request, only to
// the entry that counted it: one removed and re-added under the same ID never did.
func (pool *BlockPool) releasePeerPending(peer *bpPeer, recvSize int) {
	if peer != nil && pool.peers[peer.id] == peer {
		peer.decrPending(recvSize)
	}
}

func (pool *BlockPool) sendError(err error, peerID p2pTypes.ID) {
	if !pool.IsRunning() {
		return
	}
	// Every caller holds pool.mtx, which the errorsCh consumer takes to remove
	// a peer, so a full channel drops the report rather than deadlock.
	select {
	case pool.errorsCh <- peerError{err, peerID}:
	default:
		pool.Logger.Warn("Dropping a peer report, the errors channel is full", "peer", peerID, "err", err)
	}
}

// for debugging purposes
//
//nolint:unused
func (pool *BlockPool) debug() string {
	pool.mtx.Lock()
	defer pool.mtx.Unlock()

	var str strings.Builder
	nextHeight := pool.height + pool.requestersLen()
	for h := pool.height; h < nextHeight; h++ {
		if pool.requesters[h] == nil {
			str.WriteString(fmt.Sprintf("H(%v):X ", h))
		} else {
			str.WriteString(fmt.Sprintf("H(%v):", h))
			str.WriteString(fmt.Sprintf("B?(%v) ", pool.requesters[h].block != nil))
		}
	}
	return str.String()
}

// -------------------------------------

type bpPeer struct {
	pool        *BlockPool
	id          p2pTypes.ID
	recvMonitor *flow.Monitor

	height     int64
	numPending int32
	late       map[int64]struct{} // popped heights it was re-asked for
	timeout    *time.Timer
	didTimeout bool

	logger *slog.Logger
}

func newBPPeer(pool *BlockPool, peerID p2pTypes.ID, height int64) *bpPeer {
	peer := &bpPeer{
		pool:       pool,
		id:         peerID,
		height:     height,
		numPending: 0,
		late:       map[int64]struct{}{},
		logger:     log.NewNoopLogger(),
	}
	return peer
}

func (peer *bpPeer) setLogger(l *slog.Logger) {
	peer.logger = l
}

func (peer *bpPeer) resetMonitor() {
	peer.recvMonitor = flow.New(time.Second, time.Second*40)
	initialValue := float64(minRecvRate) * math.E
	peer.recvMonitor.SetREMA(initialValue)
}

func (peer *bpPeer) resetTimeout() {
	if peer.timeout == nil {
		peer.timeout = time.AfterFunc(peer.pool.peerTimeout, peer.onTimeout)
	} else {
		peer.timeout.Reset(peer.pool.peerTimeout)
	}
}

func (peer *bpPeer) incrPending() {
	if peer.numPending == 0 {
		peer.resetMonitor()
		peer.resetTimeout()
	}
	peer.numPending++
}

func (peer *bpPeer) decrPending(recvSize int) {
	peer.numPending--
	if peer.numPending == 0 {
		peer.timeout.Stop()
	} else {
		peer.recvMonitor.Update(recvSize)
		peer.resetTimeout()
	}
}

func (peer *bpPeer) onTimeout() {
	peer.pool.mtx.Lock()
	defer peer.pool.mtx.Unlock()

	// removePeer's Stop does not cancel a callback already waiting for the lock,
	// and a new connection may hold the ID of an entry it removed.
	if peer.pool.peers[peer.id] != peer {
		return
	}
	err := errors.New("peer did not send us anything")
	peer.pool.sendError(err, peer.id)
	peer.logger.Error("SendTimeout", "reason", err, "timeout", peer.pool.peerTimeout)
	peer.didTimeout = true
	// Removed here rather than left to the switch: the report above is lost
	// when the switch no longer holds the peer, and its requests may be the
	// ones the pool verifies next.
	peer.pool.removePeer(peer.id)
}

// -------------------------------------

type bpRequester struct {
	service.BaseService
	pool       *BlockPool
	height     int64
	gotBlockCh chan struct{}
	redoCh     chan struct{}
	roomCh     chan struct{} // signalled when grant gives the height the room it waits for

	mtx   sync.Mutex
	peer  *bpPeer // the entry the request is sent to and counted against
	block *types.Block

	// guarded by pool.mtx
	// claim is the height's share of pool.claimed: the cost of its stored
	// block, else the room for the block it expects.
	claim int64
	// turnedAwayCost is the cost of the last block at this height too large
	// for its claim, when the budget had no room for the difference. The
	// height is not asked again until grant grows its claim to it.
	turnedAwayCost int64
}

func newBPRequester(pool *BlockPool, height int64) *bpRequester {
	bpr := &bpRequester{
		pool:       pool,
		height:     height,
		gotBlockCh: make(chan struct{}, 1),
		redoCh:     make(chan struct{}, 1),
		roomCh:     make(chan struct{}, 1),

		block: nil,
	}
	bpr.BaseService = *service.NewBaseService(nil, "bpRequester", bpr)
	return bpr
}

func (bpr *bpRequester) OnStart() error {
	go bpr.requestRoutine()
	return nil
}

// setBlock returns the entry the request is counted against, nil unless
// peerID is the peer asked and no block is held, and stored unless block, of
// cost bytes, is above the two heights verified next, exceeds the height's
// claim, and the budget has no room for the difference beyond what the heights
// below waiting for room want. The caller holds pool.mtx.
func (bpr *bpRequester) setBlock(block *types.Block, peerID p2pTypes.ID, cost int64) (peer *bpPeer, stored bool) {
	pool := bpr.pool
	bpr.mtx.Lock()
	if bpr.block != nil || bpr.peer == nil || bpr.peer.id != peerID {
		bpr.mtx.Unlock()
		return nil, false
	}
	peer = bpr.peer
	// The two heights the pool verifies next are stored whatever the budget,
	// so it cannot stall on blocks held above them.
	extra := cost - bpr.claim
	if extra > 0 && !pool.isNextToVerify(bpr.height) && !pool.hasRoom(extra+pool.wantedBelow(bpr.height)) {
		// With no peer, a second answer is refused as from a peer not asked,
		// and requestRoutine asks again on any redo, once grant gives the
		// height the room this block needs.
		bpr.peer, bpr.turnedAwayCost = nil, cost
		pool.wanted += extra
		bpr.redo()
		bpr.mtx.Unlock()
		return peer, false
	}
	// The claim becomes the block's cost, so a smaller block gives room back.
	pool.claimed += extra
	bpr.block, bpr.claim, bpr.turnedAwayCost = block, cost, 0
	bpr.mtx.Unlock()
	pool.grant()

	select {
	case bpr.gotBlockCh <- struct{}{}:
	default:
	}
	return peer, true
}

func (bpr *bpRequester) getBlock() *types.Block {
	bpr.mtx.Lock()
	defer bpr.mtx.Unlock()
	return bpr.block
}

func (bpr *bpRequester) getPeer() *bpPeer {
	bpr.mtx.Lock()
	defer bpr.mtx.Unlock()
	return bpr.peer
}

// senderOf returns the peer that sent block, or "" when the requester holds
// another block or none, or the pool removed that entry. Needs pool.mtx.
func (bpr *bpRequester) senderOf(block *types.Block) p2pTypes.ID {
	bpr.mtx.Lock()
	defer bpr.mtx.Unlock()
	if bpr.block != block || bpr.pool.peers[bpr.peer.id] != bpr.peer {
		return ""
	}
	return bpr.peer.id
}

// reset clears the request for another pick, unless PopRequest has removed the
// requester. The height keeps its claim, which the block asked again for needs.
// Called from the requestRoutine, upon redo().
func (bpr *bpRequester) reset() {
	bpr.pool.mtx.Lock()
	defer bpr.pool.mtx.Unlock()
	bpr.mtx.Lock()
	defer bpr.mtx.Unlock()

	// A popped requester's block re-counted as pending below is a count no
	// pop gives back.
	if bpr.pool.requesters[bpr.height] != bpr {
		return
	}
	if bpr.block != nil {
		bpr.pool.numPending.Add(1)
	}

	bpr.peer = nil
	bpr.block = nil
	// A redo queued since names the request cleared here, so it is dropped:
	// kept, it would take the channel's one slot from the next peer's redo.
	select {
	case <-bpr.redoCh:
	default:
	}
}

// Tells bpRequester to pick another peer and try again.
// NOTE: Nonblocking, and does nothing if another redo
// was already requested. The caller holds pool.mtx, under which reset drains
// the channel, so no redo for a request reset clears can land after it.
func (bpr *bpRequester) redo() {
	select {
	case bpr.redoCh <- struct{}{}:
	default:
	}
}

// Responsible for making more requests as necessary
// Returns only when a block is found (e.g. AddBlock() is called)
func (bpr *bpRequester) requestRoutine() {
OUTER_LOOP:
	for {
		// Pick a peer to send request to.
		var peer *bpPeer
	PICK_PEER_LOOP:
		for {
			if !bpr.IsRunning() || !bpr.pool.IsRunning() {
				return
			}
			// A height waiting for room sleeps until grant gives it.
			if bpr.pool.waitsForRoom(bpr) {
				select {
				case <-bpr.roomCh:
				case <-bpr.Quit():
					return
				case <-bpr.pool.Quit():
					return
				}
				continue PICK_PEER_LOOP
			}
			peer = bpr.pool.pickIncrAvailablePeer(bpr)
			if peer == nil {
				// log.Info("No peers available", "height", height)
				time.Sleep(requestIntervalMS * time.Millisecond)
				continue PICK_PEER_LOOP
			}
			break PICK_PEER_LOOP
		}

		// Send request and wait.
		bpr.pool.sendRequest(bpr.height, peer.id)
	WAIT_LOOP:
		for {
			select {
			case <-bpr.pool.Quit():
				bpr.Stop()
				return
			case <-bpr.Quit():
				return
			case <-bpr.redoCh:
				bpr.reset()
				continue OUTER_LOOP
			case <-bpr.gotBlockCh:
				// We got a block!
				// Continue the for-loop and wait til Quit.
				continue WAIT_LOOP
			}
		}
	}
}

// BlockRequest stores a block request identified by the block Height and the PeerID responsible for
// delivering the block
type BlockRequest struct {
	Height int64
	PeerID p2pTypes.ID
}
