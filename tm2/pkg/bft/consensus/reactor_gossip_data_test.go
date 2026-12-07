package consensus

import (
	"context"
	"log/slog"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/bft/abci/example/kvstore"
	cstypes "github.com/gnolang/gno/tm2/pkg/bft/consensus/types"
	sm "github.com/gnolang/gno/tm2/pkg/bft/state"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/bitarray"
	p2pTesting "github.com/gnolang/gno/tm2/pkg/internal/p2p"
	"github.com/gnolang/gno/tm2/pkg/p2p"
	"github.com/stretchr/testify/require"
)

// gossipLogWatcher counts records by message and reports the first want on seen.
type gossipLogWatcher struct {
	want  string
	seen  chan struct{}
	mtx   sync.Mutex
	count map[string]int
}

func newGossipLogWatcher(want string) *gossipLogWatcher {
	return &gossipLogWatcher{
		want:  want,
		seen:  make(chan struct{}, 1),
		count: make(map[string]int),
	}
}

func (w *gossipLogWatcher) counted(message string) int {
	w.mtx.Lock()
	defer w.mtx.Unlock()

	return w.count[message]
}

func (w *gossipLogWatcher) Enabled(context.Context, slog.Level) bool { return true }

func (w *gossipLogWatcher) Handle(_ context.Context, r slog.Record) error {
	w.mtx.Lock()
	w.count[r.Message]++
	w.mtx.Unlock()

	if r.Message == w.want {
		select {
		case w.seen <- struct{}{}:
		default:
		}
	}

	return nil
}

func (w *gossipLogWatcher) WithAttrs([]slog.Attr) slog.Handler { return w }

func (w *gossipLogWatcher) WithGroup(string) slog.Handler { return w }

// TestGossipRoutinesHeightBelowInitialHeight drives the per-peer gossip routines
// against a peer claiming a height the blockstore of a chain starting above 1
// never held, and holds each to one pass per PeerGossipSleepDuration.
func TestGossipRoutinesHeightBelowInitialHeight(t *testing.T) {
	t.Parallel()

	const (
		initialHeight = 100
		peerHeight    = 50
		// Every branch that reports the missing height sleeps for
		// PeerGossipSleepDuration, 5ms under TestConsensusConfig, so this window
		// admits about 40 records per branch. A branch that loops without
		// sleeping produced 1587544 in a second.
		rateWindow = 200 * time.Millisecond
		rateBound  = 1000
	)

	genDoc, privVals := randGenesisDoc(1, false, 30)
	genDoc.InitialHeight = initialHeight

	state, err := sm.MakeGenesisState(genDoc)
	require.NoError(t, err)

	thisConfig, _ := ResetConfig("consensus_gossip_data_test")
	defer os.RemoveAll(thisConfig.RootDir)

	cs := newConsensusStateWithConfig(thisConfig, state, privVals[0], kvstore.NewKVStoreApplication())

	require.Equal(t, int64(initialHeight), cs.GetRoundState().Height)
	require.Equal(t, int64(0), cs.blockStore.Height())

	const (
		missingMeta   = "Failed to load block meta for peer block parts"
		missingCommit = "Failed to load block commit for catchup"
	)

	watcher := newGossipLogWatcher(missingMeta)

	// fastSync leaves the consensus state stopped, so the gossip routines AddPeer
	// spawns are the only thing running.
	reactor := NewConsensusReactor(cs, true)
	reactor.SetLogger(slog.New(watcher))
	reactor.SetEventSwitch(cs.evsw)
	require.NoError(t, reactor.Start())
	defer reactor.Stop()

	peer := p2pTesting.NewPeer(t)
	defer peer.Stop()

	reactor.InitPeer(peer)

	// StateChannel is handled above the FastSync gate, and ValidateBasic weighs
	// the height against nothing local, so the peer state takes 50 as given.
	reactor.Receive(StateChannel, peer, amino.MustMarshalAny(&NewRoundStepMessage{
		Height:          peerHeight,
		Round:           0,
		Step:            cstypes.RoundStepNewHeight,
		LastCommitRound: -1,
	}))

	ps, ok := peer.Get(types.PeerStateKey).(*PeerState)
	require.True(t, ok)
	require.Equal(t, int64(peerHeight), ps.GetRoundState().Height)

	reactor.AddPeer(peer)

	select {
	case <-watcher.seen:
	case <-time.After(ensureTimeout):
		t.Fatalf("gossipDataRoutine reported no %q", missingMeta)
	}

	time.Sleep(rateWindow)
	require.Less(t, watcher.counted(missingMeta), rateBound)
	require.Less(t, watcher.counted(missingCommit), rateBound)
}

// peerWithoutDataChannel fails every send on DataChannel, as a peer whose node
// info leaves that channel out does, and counts the sends of one message type.
type peerWithoutDataChannel struct {
	*p2pTesting.Peer
	countedType  reflect.Type
	countedSends atomic.Int64
}

func (p *peerWithoutDataChannel) Send(chID byte, msgBytes []byte) bool {
	if chID != DataChannel {
		return true
	}
	if msg, err := decodeMsg(msgBytes); err == nil && reflect.TypeOf(msg) == p.countedType {
		p.countedSends.Add(1)
	}
	return false
}

// TestGossipDataPacesFailedSends drives gossipDataRoutine into each branch that
// sends on DataChannel, against a peer that takes no send there, and holds each
// branch to about one try per PeerGossipSleepDuration.
func TestGossipDataPacesFailedSends(t *testing.T) {
	t.Parallel()

	const (
		// PeerGossipSleepDuration is 5ms under TestConsensusConfig, so a branch
		// that waits after a failed send tries about 40 times in this window,
		// and one that does not tried thousands of times.
		rateWindow = 200 * time.Millisecond
		rateBound  = 80
	)

	parts := types.NewPartSetFromData(make([]byte, 1), 1)

	tests := []struct {
		name string
		// setup puts the node and the peer's view of it in front of the branch.
		setup func(cs *ConsensusState, reactor *ConsensusReactor, peer p2p.PeerConn)
		// sent is the message type the branch sends.
		sent ConsensusMessage
	}{
		{
			name: "part of the proposal",
			setup: func(cs *ConsensusState, reactor *ConsensusReactor, peer p2p.PeerConn) {
				offerProposalParts(cs, reactor, peer, parts)
			},
			sent: &BlockPartMessage{},
		},
		{
			name: "proposal",
			setup: func(cs *ConsensusState, reactor *ConsensusReactor, peer p2p.PeerConn) {
				proposal, _ := decideProposal(cs, NewValidatorStub(cs.privValidator, 0), cs.Height, 0)
				cs.mtx.Lock()
				cs.Proposal = proposal
				cs.mtx.Unlock()

				receiveRoundStep(reactor, peer, cs.Height)
			},
			sent: &ProposalMessage{},
		},
		{
			name: "part of a stored block, for catch-up",
			setup: func(cs *ConsensusState, reactor *ConsensusReactor, peer p2p.PeerConn) {
				storeForCatchup(cs, reactor, peer, parts)
			},
			sent: &BlockPartMessage{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cs, reactor := newStoppedConsensusReactor(t)

			peer := &peerWithoutDataChannel{
				Peer:        p2pTesting.NewPeer(t),
				countedType: reflect.TypeOf(tc.sent),
			}
			defer peer.Stop()

			// setup's Receive calls need the PeerState InitPeer stores.
			reactor.InitPeer(peer)
			tc.setup(cs, reactor, peer)
			reactor.AddPeer(peer)

			require.Eventually(t, func() bool { return peer.countedSends.Load() > 0 },
				ensureTimeout, time.Millisecond, "the branch sent nothing")

			start := peer.countedSends.Load()
			time.Sleep(rateWindow)
			require.Less(t, peer.countedSends.Load()-start, int64(rateBound))
		})
	}
}

// TestGossipDataSendsPartsWithoutWaiting feeds a peer that takes every send a
// block of many parts, and requires every part sent before the routine could
// have waited PeerGossipSleepDuration after each.
func TestGossipDataSendsPartsWithoutWaiting(t *testing.T) {
	t.Parallel()

	const (
		partCount = 100
		interval  = 50 * time.Millisecond
		// A wait after each sent part takes partCount * interval, 5s.
		sendBound = time.Second
	)

	// One byte a part, so partCount parts.
	parts := types.NewPartSetFromData(make([]byte, partCount), 1)
	require.Equal(t, partCount, parts.Total())

	tests := []struct {
		name string
		// setup gives the node the parts and puts the peer in front of the
		// branch that sends them.
		setup func(cs *ConsensusState, reactor *ConsensusReactor, peer p2p.PeerConn, parts *types.PartSet)
	}{
		{name: "parts of the proposal", setup: offerProposalParts},
		{name: "parts of a stored block, for catch-up", setup: storeForCatchup},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cs, reactor := newStoppedConsensusReactor(t)
			cs.config.PeerGossipSleepDuration = interval

			peer := p2pTesting.NewPeer(t)
			defer peer.Stop()

			reactor.InitPeer(peer)
			tc.setup(cs, reactor, peer, parts)
			reactor.AddPeer(peer)

			ps := peer.Get(types.PeerStateKey).(*PeerState)
			require.Eventually(t, func() bool {
				sent := ps.GetRoundState().ProposalBlockParts
				return sent != nil && sent.IsFull()
			}, sendBound, time.Millisecond)
		})
	}
}

// newStoppedConsensusReactor returns a running reactor over a one-validator
// consensus state that stays stopped, so the round state changes only where
// the test changes it.
func newStoppedConsensusReactor(t *testing.T) (*ConsensusState, *ConsensusReactor) {
	t.Helper()

	state, privVals := randGenesisState(1, false, 30)

	thisConfig, _ := ResetConfig("consensus_gossip_send_test")
	t.Cleanup(func() { os.RemoveAll(thisConfig.RootDir) })

	cs := newConsensusStateWithConfig(thisConfig, state, privVals[0], kvstore.NewKVStoreApplication())

	// fastSync leaves the consensus state stopped.
	reactor := NewConsensusReactor(cs, true)
	reactor.SetEventSwitch(cs.evsw)
	require.NoError(t, reactor.Start())
	t.Cleanup(func() { reactor.Stop() })

	return cs, reactor
}

// offerProposalParts makes parts the node's proposal block at its height, and
// has peer take their header while holding none of them, so the block part
// branch picks one to send.
func offerProposalParts(cs *ConsensusState, reactor *ConsensusReactor, peer p2p.PeerConn, parts *types.PartSet) {
	cs.mtx.Lock()
	cs.ProposalBlockParts = parts
	cs.mtx.Unlock()

	receiveRoundStep(reactor, peer, cs.Height)
	reactor.Receive(StateChannel, peer, amino.MustMarshalAny(&NewValidBlockMessage{
		Height:           cs.Height,
		Round:            0,
		BlockPartsHeader: parts.Header(),
		BlockParts:       bitarray.NewBitArray(parts.Total()),
	}))
}

// storeForCatchup stores a block made of parts, moves the node one height past
// it, and has peer report that block's height, so the catch-up branch sends it.
func storeForCatchup(cs *ConsensusState, reactor *ConsensusReactor, peer p2p.PeerConn, parts *types.PartSet) {
	block, _ := cs.createProposalBlock()
	cs.blockStore.SaveBlock(block, parts, &types.Commit{})
	cs.mtx.Lock()
	cs.Height = block.Height + 1
	cs.mtx.Unlock()

	receiveRoundStep(reactor, peer, block.Height)
}

// receiveRoundStep hands reactor a NewRoundStepMessage from peer at height,
// round 0, step NewHeight.
func receiveRoundStep(reactor *ConsensusReactor, peer p2p.PeerConn, height int64) {
	reactor.Receive(StateChannel, peer, amino.MustMarshalAny(&NewRoundStepMessage{
		Height:          height,
		Round:           0,
		Step:            cstypes.RoundStepNewHeight,
		LastCommitRound: -1,
	}))
}
