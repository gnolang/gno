package mempool

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"reflect"
	"sync"
	"time"

	"github.com/gnolang/gno/tm2/pkg/amino"
	cfg "github.com/gnolang/gno/tm2/pkg/bft/mempool/config"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/clist"
	"github.com/gnolang/gno/tm2/pkg/p2p"
)

const (
	MempoolChannel = byte(0x30)

	peerCatchupSleepIntervalMS = 100 // If peer is behind, sleep this amount

	// UnknownPeerID is the peer ID to use when running CheckTx when there is
	// no peer (e.g. RPC)
	UnknownPeerID uint16 = 0

	maxActiveIDs = math.MaxUint16

	// maxTxMsgSize is the MempoolChannel's RecvMessageCapacity: a TxMessage
	// carrying the largest transaction any chain's consensus params admit, since
	// Block.MaxTxBytes has to leave MaxBlockOverheadBytes of Block.MaxDataBytes,
	// which is capped at MaxBlockDataBytesLimit. It takes the ceiling rather than
	// the chain's current MaxTxBytes, which the app's EndBlock can change at any
	// height while the channel's capacity is read once, when the reactor joins
	// the switch.
	maxTxMsgSize = int(types.MaxBlockDataBytesLimit-types.MaxBlockOverheadBytes) + txMsgFieldsBytes

	// txMsgFieldsBytes covers a TxMessage's type URL and amino's framing, which
	// measure 25 bytes on the largest transaction
	// (TestChannelCapacityFitsLargestTx).
	txMsgFieldsBytes = 64
)

// Reactor handles mempool tx broadcasting amongst peers.
// It maintains a map from peer connection to counter, to prevent gossiping txs
// to the peers you received it from.
type Reactor struct {
	p2p.BaseReactor
	config  *cfg.MempoolConfig
	mempool *CListMempool
	ids     *mempoolIDs
}

// mempoolIDs keys reservations on the peer connection rather than on its peer
// ID. Two connections can hold the same peer ID at once, while a reconnect
// supersedes a connection the switch has not finished tearing down, and each
// has to give back only the ID it took: keyed on the peer ID, the superseded
// connection's Reclaim would strip the live one, leaving it to gossip under
// UnknownPeerID for the rest of its life.
//
// The switch hands every reactor hook the same PeerConn for a connection
// (peer.createMConnection closes over it for Receive and OnPeerError), so a
// connection is its own identity here.
type mempoolIDs struct {
	mtx       sync.RWMutex
	peerMap   map[p2p.PeerConn]uint16
	nextID    uint16              // assumes that a node will never have over 65536 active peers
	activeIDs map[uint16]struct{} // used to check if a given mempoolID key is used, the value doesn't matter
}

// ReserveForPeer assigns the next unused ID to the peer connection, unless it
// already holds one.
func (ids *mempoolIDs) ReserveForPeer(peer p2p.PeerConn) {
	ids.mtx.Lock()
	defer ids.mtx.Unlock()

	if _, reserved := ids.peerMap[peer]; reserved {
		return
	}

	curID := ids.nextMempoolPeerID()
	ids.peerMap[peer] = curID
	ids.activeIDs[curID] = struct{}{}
}

// nextMempoolPeerID returns the next unused peer ID to use.
// This assumes that ids's mutex is already locked.
func (ids *mempoolIDs) nextMempoolPeerID() uint16 {
	if len(ids.activeIDs) == maxActiveIDs {
		panic(fmt.Sprintf("node has maximum %d active IDs and wanted to get one more", maxActiveIDs))
	}

	_, idExists := ids.activeIDs[ids.nextID]
	for idExists {
		ids.nextID++
		_, idExists = ids.activeIDs[ids.nextID]
	}
	curID := ids.nextID
	ids.nextID++
	return curID
}

// Reclaim returns the ID reserved for the peer connection back to unused pool.
func (ids *mempoolIDs) Reclaim(peer p2p.PeerConn) {
	ids.mtx.Lock()
	defer ids.mtx.Unlock()

	removedID, ok := ids.peerMap[peer]
	if ok {
		delete(ids.activeIDs, removedID)
		delete(ids.peerMap, peer)
	}
}

// GetForPeer returns an ID reserved for the peer connection.
func (ids *mempoolIDs) GetForPeer(peer p2p.PeerConn) uint16 {
	ids.mtx.RLock()
	defer ids.mtx.RUnlock()

	return ids.peerMap[peer]
}

func newMempoolIDs() *mempoolIDs {
	return &mempoolIDs{
		peerMap:   make(map[p2p.PeerConn]uint16),
		activeIDs: map[uint16]struct{}{0: {}},
		nextID:    1, // reserve unknownPeerID(0) for mempoolReactor.BroadcastTx
	}
}

// NewReactor returns a new Reactor with the given config and mempool.
func NewReactor(config *cfg.MempoolConfig, mempool *CListMempool) *Reactor {
	memR := &Reactor{
		config:  config,
		mempool: mempool,
		ids:     newMempoolIDs(),
	}
	memR.BaseReactor = *p2p.NewBaseReactor("Reactor", memR)
	return memR
}

// SetLogger sets the Logger on the reactor and the underlying mempool.
func (memR *Reactor) SetLogger(l *slog.Logger) {
	memR.Logger = l
	memR.mempool.SetLogger(l)
}

// OnStart implements p2p.BaseReactor.
func (memR *Reactor) OnStart() error {
	if !memR.config.Broadcast {
		memR.Logger.Info("Tx broadcasting is disabled")
	}
	return nil
}

// GetChannels implements Reactor.
// It returns the list of channels for this reactor.
func (memR *Reactor) GetChannels() []*p2p.ChannelDescriptor {
	return []*p2p.ChannelDescriptor{
		{
			ID:                  MempoolChannel,
			Priority:            5,
			RecvMessageCapacity: maxTxMsgSize,
		},
	}
}

// InitPeer implements Reactor.
// It reserves the peer's mempool ID before the switch starts the peer.
func (memR *Reactor) InitPeer(peer p2p.PeerConn) p2p.PeerConn {
	memR.ids.ReserveForPeer(peer)

	return peer
}

// AddPeer implements Reactor.
// It starts a broadcast routine ensuring all txs are forwarded to the given peer.
func (memR *Reactor) AddPeer(peer p2p.PeerConn) {
	go memR.broadcastTxRoutine(peer)
}

// RemovePeer implements Reactor.
func (memR *Reactor) RemovePeer(peer p2p.PeerConn, reason any) {
	memR.ids.Reclaim(peer)
	// broadcast routine checks if peer is gone and returns
}

// Receive implements Reactor.
// It adds any received transactions to the mempool.
func (memR *Reactor) Receive(chID byte, src p2p.PeerConn, msgBytes []byte) {
	msg, err := memR.decodeMsg(msgBytes)
	if err != nil {
		memR.Logger.Error("Error decoding mempool message", "src", src, "chId", chID, "err", err, "bytes", len(msgBytes))
		memR.Switch.StopPeerForError(src, err)
		return
	}
	memR.Logger.Debug("Receive", "src", src, "chId", chID, "type", reflect.TypeOf(msg), "bytes", len(msgBytes))

	switch msg := msg.(type) {
	case *TxMessage:
		mempoolID := memR.ids.GetForPeer(src)
		err := memR.mempool.CheckTxWithInfo(msg.Tx, nil, TxInfo{SenderID: mempoolID})
		switch {
		case errors.Is(err, ErrTxInCache):
			// Every peer gossiping a transaction sends it, so each copy after
			// the first is expected. Logging the error would add its verbose
			// form to each line
			memR.Logger.Debug("Tx already in cache", "tx", txID(msg.Tx))
		case err != nil:
			memR.Logger.Info("Could not check tx", "tx", txID(msg.Tx), "err", err)
		}
		// broadcasting happens from go routines per peer
	default:
		memR.Logger.Error(fmt.Sprintf("Unknown message type %v", reflect.TypeOf(msg)))
	}
}

// PeerState describes the state of a peer.
type PeerState interface {
	GetHeight() int64
}

// Send new mempool txs to peer.
func (memR *Reactor) broadcastTxRoutine(peer p2p.PeerConn) {
	if !memR.config.Broadcast {
		return
	}

	mempoolID := memR.ids.GetForPeer(peer)
	var next *clist.CElement
	for {
		// In case of both next.NextWaitChan() and peer.Quit() are variable at the same time
		if !memR.IsRunning() || !peer.IsRunning() {
			return
		}
		// This happens because the CElement we were looking at got garbage
		// collected (removed). That is, .NextWait() returned nil. Go ahead and
		// start from the beginning.
		if next == nil {
			select {
			case <-memR.mempool.TxsWaitChan(): // Wait until a tx is available
				if next = memR.mempool.TxsFront(); next == nil {
					continue
				}
			case <-peer.Quit():
				return
			case <-memR.Quit():
				return
			}
		}

		memTx := next.Value.(*mempoolTx)

		// make sure the peer is up to date
		peerState, ok := peer.Get(types.PeerStateKey).(PeerState)
		if !ok {
			// Peer does not have a state yet. We set it in the consensus reactor, but
			// when we add peer in MultiplexSwitch, the order we call reactors#AddPeer is
			// different every time due to us using a map. Sometimes other reactors
			// will be initialized before the consensus reactor. We should wait a few
			// milliseconds and retry.
			time.Sleep(peerCatchupSleepIntervalMS * time.Millisecond)
			continue
		}
		if peerState.GetHeight() < memTx.Height()-1 { // Allow for a lag of 1 block
			time.Sleep(peerCatchupSleepIntervalMS * time.Millisecond)
			continue
		}

		// ensure peer hasn't already sent us this tx
		if _, ok := memTx.senders.Load(mempoolID); !ok {
			// send memTx
			msg := &TxMessage{Tx: memTx.tx}
			success := peer.Send(MempoolChannel, amino.MustMarshalAny(msg))
			if !success {
				time.Sleep(peerCatchupSleepIntervalMS * time.Millisecond)
				continue
			}
		}

		select {
		case <-next.NextWaitChan():
			// see the start of the for loop for nil check
			next = next.Next()
		case <-peer.Quit():
			return
		case <-memR.Quit():
			return
		}
	}
}

// -----------------------------------------------------------------------------
// Messages

// MempoolMessage is a message sent or received by the Reactor.
//
// Only this package's types have assertMempoolMessage, so amino refuses a
// registered type of any other package before decoding it, and its decode
// error, which can quote what a peer sent at any length, never reaches the
// log.
type MempoolMessage interface {
	assertMempoolMessage()
}

func (*TxMessage) assertMempoolMessage() {}

func (memR *Reactor) decodeMsg(bz []byte) (msg MempoolMessage, err error) {
	err = amino.Unmarshal(bz, &msg)
	return
}

// -------------------------------------

// TxMessage is a MempoolMessage containing a transaction.
type TxMessage struct {
	Tx types.Tx
}

// String returns a string representation of the TxMessage.
func (m *TxMessage) String() string {
	return fmt.Sprintf("[TxMessage %v]", m.Tx)
}
