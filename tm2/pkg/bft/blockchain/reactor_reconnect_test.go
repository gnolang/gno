package blockchain

import (
	"testing"
	"time"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/p2p"
	p2pmock "github.com/gnolang/gno/tm2/pkg/p2p/mock"
	"github.com/stretchr/testify/require"
)

// reconnectSwitch is a swappingSwitch that sends each connection it stops on
// a channel.
type reconnectSwitch struct {
	swappingSwitch
	stopped chan p2p.PeerConn
}

func (s *reconnectSwitch) StopPeerForError(peer p2p.PeerConn, _ error) {
	s.stopped <- peer
}

// startReconnectReactor starts a fast-syncing reactor whose switch holds
// oldConn, and has the pool ask oldConn for blocks.
func startReconnectReactor(t *testing.T) (*BlockchainReactor, *reconnectSwitch, *p2pmock.Peer, *p2pmock.Peer) {
	t.Helper()

	bcR := newServingReactor(t, 0, 10)

	oldConn, newConn := newPeer(), newPeer()
	oldConn.TrySendFn = func(byte, []byte) bool { return true }
	newConn.TrySendFn = func(byte, []byte) bool { return true }

	sw := &reconnectSwitch{stopped: make(chan p2p.PeerConn, 10)}
	sw.peer.Store(oldConn)
	bcR.SetSwitch(sw)
	require.NoError(t, bcR.Start())
	t.Cleanup(func() { bcR.Stop() })

	bcR.Receive(BlockchainChannel, oldConn, amino.MustMarshalAny(&bcStatusResponseMessage{Height: 5}))
	require.Eventually(t, func() bool { return bcR.pool.IsWaitingOn(oldConn.ID()) }, 5*time.Second, time.Millisecond)

	return bcR, sw, oldConn, newConn
}

// requireNoStop fails if any connection is stopped within the time the pool
// routine takes to read a report.
func requireNoStop(t *testing.T, sw *reconnectSwitch) {
	t.Helper()

	require.Never(t, func() bool { return len(sw.stopped) > 0 }, 100*time.Millisecond, 5*time.Millisecond,
		"a report about the old connection stopped a connection")
}

// A block the pool did not ask for, sent by a connection that another under
// the same peer ID has just replaced in the peer set, stops the connection
// that sent it, not the one that replaced it.
func TestUnrequestedBlockFromReplacedConnection(t *testing.T) {
	bcR, sw, oldConn, newConn := startReconnectReactor(t)

	sw.peer.Store(newConn)
	unrequested := types.MakeBlock(50, nil, types.NewCommit(types.BlockID{}, nil))
	bcR.Receive(BlockchainChannel, oldConn, amino.MustMarshalAny(&bcBlockResponseMessage{Block: unrequested}))

	select {
	case stopped := <-sw.stopped:
		require.True(t, stopped == oldConn, "a block from the old connection stopped the new one")
	case <-time.After(5 * time.Second):
		t.Fatal("the connection that sent an unrequested block was not stopped")
	}
	requireNoStop(t, sw)
}

// A peer's timeout that fires as its connection goes away, and reaches the
// pool only once a new connection holds the peer ID, does not stop the new
// connection.
func TestTimeoutOfRemovedConnection(t *testing.T) {
	bcR, sw, oldConn, newConn := startReconnectReactor(t)

	// Fire the old entry's timer while holding the pool's lock, as a removal
	// holding it would, so the callback waits for the lock.
	bcR.pool.mtx.Lock()
	bcR.pool.peers[oldConn.ID()].timeout.Reset(time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	bcR.pool.removePeer(oldConn.ID())
	sw.peer.Store(newConn)
	// Stand in for the new connection's status: an entry under the same ID, at
	// a height no requester asks for, so its own timer never starts.
	bcR.pool.peers[newConn.ID()] = newBPPeer(bcR.pool, newConn.ID(), 0)
	bcR.pool.mtx.Unlock()

	requireNoStop(t, sw)
}
