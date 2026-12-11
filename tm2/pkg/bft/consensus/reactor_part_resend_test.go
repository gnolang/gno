package consensus

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gnolang/gno/tm2/pkg/amino"
	cnscfg "github.com/gnolang/gno/tm2/pkg/bft/consensus/config"
	cstypes "github.com/gnolang/gno/tm2/pkg/bft/consensus/types"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/bitarray"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/p2p/mock"
	"github.com/gnolang/gno/tm2/pkg/service"
	"github.com/stretchr/testify/require"
)

// resendInterval is long enough that a paced re-send of a whole block cannot
// finish inside resendWindow, while an unpaced one finishes well within it.
const (
	resendInterval = time.Second
	resendWindow   = 3 * time.Second
	tick           = 10 * time.Millisecond
)

// partCountingPeer returns a running peer that counts the block parts the
// reactor sends it, already added to the reactor.
func partCountingPeer(t *testing.T, conR *ConsensusReactor) (*mock.Peer, *atomic.Int64) {
	t.Helper()

	var (
		sent atomic.Int64
		kv   sync.Map
	)
	peer := &mock.Peer{
		SendFn: func(ch byte, data []byte) bool {
			if ch == DataChannel {
				if msg, err := decodeMsg(data); err == nil {
					if _, ok := msg.(*BlockPartMessage); ok {
						sent.Add(1)
					}
				}
			}
			return true
		},
		SetFn: func(k string, v any) { kv.Store(k, v) },
		GetFn: func(k string) any {
			v, _ := kv.Load(k)
			return v
		},
	}
	peer.BaseService = *service.NewBaseService(log.NewNoopLogger(), "peer", peer)
	require.NoError(t, peer.Start())
	t.Cleanup(func() { peer.BaseService.Stop() })

	conR.InitPeer(peer)
	conR.AddPeer(peer)
	return peer, &sent
}

// startStoredBlockReactor stores a block holding a 900 KiB transaction at
// height 1, moves cs to height 2 with proposalParts as its proposal block, and
// starts a reactor on it.
func startStoredBlockReactor(t *testing.T, cs *ConsensusState, proposalParts *types.PartSet) (*ConsensusReactor, *types.PartSet) {
	t.Helper()

	stored, storedParts := cs.state.MakeBlock(1, []types.Tx{make([]byte, 900*1024)}, &types.Commit{},
		cs.state.Validators.GetProposer().Address)
	cs.blockStore.SaveBlock(stored, storedParts, &types.Commit{})
	cs.mtx.Lock()
	cs.Height = 2
	cs.ProposalBlockParts = proposalParts
	cs.mtx.Unlock()

	// Fast sync keeps the consensus state stopped, so the round state holds still.
	conR := NewConsensusReactor(cs, true)
	conR.SetLogger(log.NewNoopLogger())
	require.NoError(t, conR.Start())
	t.Cleanup(func() { conR.Stop() })
	return conR, storedParts
}

// requireFastCopy sends msgs as the peer and requires the reactor to send it
// total more block parts at once, well inside one resendInterval.
func requireFastCopy(t *testing.T, conR *ConsensusReactor, peer *mock.Peer, sent *atomic.Int64, total int, msgs ...ConsensusMessage) {
	t.Helper()

	before := sent.Load()
	for _, msg := range msgs {
		conR.Receive(StateChannel, peer, amino.MustMarshalAny(msg))
	}
	require.Eventually(t, func() bool { return sent.Load() > before }, 5*time.Second, tick, "no part was sent")
	require.Eventually(t, func() bool { return sent.Load()-before >= int64(total) }, resendInterval/2, tick,
		"the block was not sent at once")
}

// requirePacedResend sends msg as the peer and requires the reactor not to send
// it the whole block within resendWindow, and to keep sending parts after it.
func requirePacedResend(t *testing.T, conR *ConsensusReactor, peer *mock.Peer, sent *atomic.Int64, total int, msg ConsensusMessage) {
	t.Helper()

	before := sent.Load()
	conR.Receive(StateChannel, peer, amino.MustMarshalAny(msg))
	require.Never(t, func() bool { return sent.Load()-before >= int64(total) }, resendWindow, tick,
		"the peer cleared its part bit array and got the whole block again at once")
	after := sent.Load()
	require.Eventually(t, func() bool { return sent.Load() > after }, 2*resendInterval, tick,
		"the peer cleared its part bit array and stopped getting parts")
}

// A peer behind this node is sent a stored block at full speed, and again at
// full speed each time it clears its part bit array, copiesPerBlock copies in
// all. Clearing it once more gets it the block one part per
// PeerBlockPartResendInterval.
func TestCatchupBlockResendIsPaced(t *testing.T) {
	css, cleanup := randConsensusNet(1, "catchup_block_resend", newMockTickerFunc(false), newPersistentKVStore)
	defer cleanup()
	css[0].config.PeerBlockPartResendInterval = resendInterval

	reactors, blocksSubs, eventSwitches, p2pSwitches := startConsensusNet(t, css, 1)
	defer stopConsensusNet(log.NewTestingLogger(t), reactors, eventSwitches, p2pSwitches)
	// Read every new block event, since consensus blocks on firing one.
	go func() {
		for {
			select {
			case _, ok := <-blocksSubs[0]:
				if !ok {
					return
				}
			case <-t.Context().Done():
				return
			}
		}
	}()

	// A 900 KiB transaction makes a block of 15 parts, too many for the refill
	// alone to send inside resendWindow.
	require.NoError(t, assertMempool(css[0].txNotifier).CheckTx(make([]byte, 900*1024), nil))
	var (
		height int64
		header types.PartSetHeader
	)
	require.Eventually(t, func() bool {
		for h := int64(1); h <= css[0].blockStore.Height(); h++ {
			if meta := css[0].blockStore.LoadBlockMeta(h); meta != nil && meta.BlockID.PartsHeader.Total >= 10 {
				height, header = h, meta.BlockID.PartsHeader
				return true
			}
		}
		return false
	}, 20*time.Second, tick, "no block of 10 parts or more was committed")
	require.Eventually(t, func() bool {
		return reactors[0].conS.GetRoundState().Height > height
	}, 20*time.Second, tick, "consensus did not move past the block's height")

	roundStep := func(round int) ConsensusMessage {
		return &NewRoundStepMessage{Height: height, Round: round, Step: cstypes.RoundStepCommit, LastCommitRound: -1}
	}
	noParts := &NewValidBlockMessage{
		Height:           height,
		Round:            1,
		BlockPartsHeader: header,
		BlockParts:       bitarray.NewBitArray(header.Total),
		IsCommit:         true,
	}
	tests := []struct {
		name  string
		reset func(i int) ConsensusMessage // the peer's i-th clear, from 0
	}{
		{name: "round bump", reset: func(i int) ConsensusMessage { return roundStep(i + 2) }},
		{name: "valid block with no parts", reset: func(int) ConsensusMessage { return noParts }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			peer, sent := partCountingPeer(t, reactors[0])

			requireFastCopy(t, reactors[0], peer, sent, header.Total, roundStep(1))
			for i := range copiesPerBlock - 1 {
				requireFastCopy(t, reactors[0], peer, sent, header.Total, tc.reset(i))
			}
			requirePacedResend(t, reactors[0], peer, sent, header.Total, tc.reset(copiesPerBlock-1))
		})
	}
}

// A peer at this node's height is sent the proposal block at full speed, and
// again at full speed each time it clears its part bit array, copiesPerBlock
// copies in all. Clearing it once more gets it the block one part per
// PeerBlockPartResendInterval.
func TestProposalBlockResendIsPaced(t *testing.T) {
	cs, _ := randConsensusState(1)
	cs.config.PeerBlockPartResendInterval = resendInterval
	parts := types.NewPartSetFromData(make([]byte, 16*types.BlockPartSizeBytes), types.BlockPartSizeBytes)
	cs.mtx.Lock()
	cs.ProposalBlockParts = parts
	rs := cs.RoundState
	cs.mtx.Unlock()

	// Fast sync keeps the consensus state stopped, so the round state holds still.
	conR := NewConsensusReactor(cs, true)
	conR.SetLogger(log.NewNoopLogger())
	require.NoError(t, conR.Start())
	defer conR.Stop()

	peer, sent := partCountingPeer(t, conR)
	total := parts.Header().Total
	noParts := &NewValidBlockMessage{
		Height:           rs.Height,
		Round:            rs.Round,
		BlockPartsHeader: parts.Header(),
		BlockParts:       bitarray.NewBitArray(total),
	}

	requireFastCopy(t, conR, peer, sent, total,
		&NewRoundStepMessage{Height: rs.Height, Round: rs.Round, Step: cstypes.RoundStepPropose, LastCommitRound: -1},
		noParts)
	for range copiesPerBlock - 1 {
		requireFastCopy(t, conR, peer, sent, total, noParts)
	}
	requirePacedResend(t, conR, peer, sent, total, noParts)
}

// A peer still downloading the proposal block at a polka announces the parts it
// holds on every later prevote, until it holds them all, so each announcement
// gets it the parts still in flight again. Those re-sends still leave the next
// round's re-proposal of the block at full speed.
func TestPolkaAnnouncementsKeepRoundResendFast(t *testing.T) {
	cs, _ := randConsensusState(1)
	cs.config.PeerBlockPartResendInterval = resendInterval
	parts := types.NewPartSetFromData(make([]byte, 16*types.BlockPartSizeBytes), types.BlockPartSizeBytes)
	cs.mtx.Lock()
	cs.ProposalBlockParts = parts
	rs := cs.RoundState
	cs.mtx.Unlock()

	// Fast sync keeps the consensus state stopped, so the round state holds still.
	conR := NewConsensusReactor(cs, true)
	conR.SetLogger(log.NewNoopLogger())
	require.NoError(t, conR.Start())
	defer conR.Stop()

	peer, sent := partCountingPeer(t, conR)
	total := parts.Header().Total
	roundStep := func(round int) ConsensusMessage {
		return &NewRoundStepMessage{Height: rs.Height, Round: round, Step: cstypes.RoundStepPropose, LastCommitRound: -1}
	}
	holding := func(round, held int) ConsensusMessage {
		bits := bitarray.NewBitArray(total)
		for i := range held {
			bits.SetIndex(i, true)
		}
		return &NewValidBlockMessage{Height: rs.Height, Round: round, BlockPartsHeader: parts.Header(), BlockParts: bits}
	}

	requireFastCopy(t, conR, peer, sent, total, roundStep(rs.Round), holding(rs.Round, 0))
	// The polka and the prevote after it, while most parts are still on the wire.
	requireFastCopy(t, conR, peer, sent, total-3, holding(rs.Round, 3))
	requireFastCopy(t, conR, peer, sent, total-5, holding(rs.Round, 5))
	// The next round re-proposes the block, and the peer holds none of it again.
	// Its header would come with this node's proposal; the announcement stands in.
	requireFastCopy(t, conR, peer, sent, total, roundStep(rs.Round+1), holding(rs.Round+1, 0))
	requirePacedResend(t, conR, peer, sent, total, holding(rs.Round+1, 0))
}

// A peer one height behind may name either the stored block or the current
// proposal in its NewValidBlockMessage. Switching between the two gets it each
// block at full speed copiesPerBlock times, and one more copy of either one
// part per PeerBlockPartResendInterval, because each send path keeps its own
// budget.
func TestCatchupAndProposalBudgetsAreSeparate(t *testing.T) {
	cs, _ := randConsensusState(1)
	cs.config.PeerBlockPartResendInterval = resendInterval
	proposalParts := types.NewPartSetFromData(make([]byte, 16*types.BlockPartSizeBytes), types.BlockPartSizeBytes)
	conR, storedParts := startStoredBlockReactor(t, cs, proposalParts)

	peer, sent := partCountingPeer(t, conR)
	noParts := func(header types.PartSetHeader) ConsensusMessage {
		return &NewValidBlockMessage{
			Height:           1,
			BlockPartsHeader: header,
			BlockParts:       bitarray.NewBitArray(header.Total),
			IsCommit:         true,
		}
	}
	storedHeader, proposalHeader := storedParts.Header(), proposalParts.Header()

	requireFastCopy(t, conR, peer, sent, storedHeader.Total,
		&NewRoundStepMessage{Height: 1, Step: cstypes.RoundStepCommit, LastCommitRound: -1})
	requireFastCopy(t, conR, peer, sent, proposalHeader.Total, noParts(proposalHeader))
	for range copiesPerBlock - 1 {
		requireFastCopy(t, conR, peer, sent, storedHeader.Total, noParts(storedHeader))
		requireFastCopy(t, conR, peer, sent, proposalHeader.Total, noParts(proposalHeader))
	}
	requirePacedResend(t, conR, peer, sent, storedHeader.Total, noParts(storedHeader))
	requirePacedResend(t, conR, peer, sent, proposalHeader.Total, noParts(proposalHeader))
}

// Networks run PeerGossipSleepDuration as low as 10ms. A peer behind this node
// that names a higher round every 20ms, clearing its part bit array each time,
// still gets a stored block one part per default PeerBlockPartResendInterval,
// 100ms, once its fast copies are spent: about 20 parts in 2s.
func TestPacedResendIgnoresGossipSleep(t *testing.T) {
	const window = 2 * time.Second
	interval := cnscfg.DefaultConsensusConfig().PeerBlockPartResendInterval
	cs, _ := randConsensusState(1)
	cs.config.PeerGossipSleepDuration = 10 * time.Millisecond
	cs.config.PeerBlockPartResendInterval = interval
	conR, storedParts := startStoredBlockReactor(t, cs, nil)

	peer, sent := partCountingPeer(t, conR)
	round := 0
	nextRound := func() ConsensusMessage {
		round++
		return &NewRoundStepMessage{Height: 1, Round: round, Step: cstypes.RoundStepCommit, LastCommitRound: -1}
	}
	total := storedParts.Header().Total
	// The budget refills from the first part taken, so parts given back while
	// the fast copies are still sending go out at the window's start.
	firstPart := time.Now()
	for range copiesPerBlock {
		requireFastCopy(t, conR, peer, sent, total, nextRound())
	}

	before := sent.Load()
	for start := time.Now(); time.Since(start) < window; time.Sleep(20 * time.Millisecond) {
		conR.Receive(StateChannel, peer, amino.MustMarshalAny(nextRound()))
	}
	wantParts := int(time.Since(firstPart) / interval)
	// One part either way from where the window falls against the refill
	// clock, and two more for a loaded runner.
	require.InDelta(t, wantParts, sent.Load()-before, 3, "parts sent in %s", window)
}

func TestPartBudget(t *testing.T) {
	const interval = 100 * time.Millisecond
	ps := NewPeerState(&mock.Peer{})
	a := types.PartSetHeader{Total: 2, Hash: []byte("a")}
	b := types.PartSetHeader{Total: 2, Hash: []byte("b")}
	budget := &ps.catchupParts
	start := time.Unix(0, 0)
	take := func(header types.PartSetHeader, at time.Duration) time.Duration {
		return ps.takeBlockPart(budget, header, interval, start.Add(at))
	}

	fast := copiesPerBlock * a.Total
	for range fast {
		require.Zero(t, take(a, 0), "a part of the fast copies")
	}
	require.Equal(t, interval, take(a, 0), "a part past the fast copies")
	require.Equal(t, 40*time.Millisecond, take(a, 60*time.Millisecond), "a part before the interval ends")
	require.Zero(t, take(a, interval), "a part once the interval ends")
	require.Equal(t, interval, take(a, interval), "a second part in one interval")
	require.Zero(t, take(a, 5*interval/2), "a part half an interval late")
	require.Zero(t, take(a, 3*interval), "a part when the next interval ends")
	// A pause long enough to give every part back.
	for range fast {
		require.Zero(t, take(a, 100*interval), "a part after a long pause")
	}
	require.Equal(t, interval, take(a, 100*interval), "a part past the fast copies after a long pause")

	require.Zero(t, take(b, 100*interval), "a part of another block")

	// The config accepts a zero PeerBlockPartResendInterval, which sends every part.
	for range (copiesPerBlock + 1) * b.Total {
		require.Zero(t, ps.takeBlockPart(&ps.proposalParts, b, 0, start), "a part with a zero interval")
	}
}
