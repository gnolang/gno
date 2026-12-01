package discovery

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"slices"
	"sync"
	"time"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/p2p"
	"github.com/gnolang/gno/tm2/pkg/p2p/conn"
	"github.com/gnolang/gno/tm2/pkg/p2p/types"
)

const (
	// Channel is the unique channel for the peer discovery protocol
	Channel = byte(0x50)

	// discoveryInterval is the peer discovery interval, for random peers
	discoveryInterval = time.Second * 3

	// maxPeersShared is the maximum number of peers shared in the discovery request.
	// The switch queues at most maxDialQueuePerSource dials from one source,
	// so the two stay equal
	maxPeersShared = 30

	// maxAddressBytes is the longest address a Response carries, encoded as
	// the string id@host:port:
	//   - 3: the field tag, and a length prefix of 2 bytes past 127
	//   - 83: the ID's bech32 prefix at its longest, per BIP 173, which
	//     crypto.SetBech32Prefixes enforces
	//   - 39: the rest of the ID, the "1" separator, 32 characters for its 20
	//     bytes and a 6-character checksum; a gno.land ID is 40 characters
	//   - 48: the longest IPv6 host and port, with the "@",
	//     "@[ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff]:65535"
	maxAddressBytes = 3 + 83 + 39 + 48

	// maxMsgSize is the channel's RecvMessageCapacity: a Response carrying
	// maxPeersShared addresses at maxAddressBytes, and 1 KiB for its envelope
	maxMsgSize = maxPeersShared*maxAddressBytes + 1024
)

// descriptor is the constant peer discovery protocol descriptor
var descriptor = &conn.ChannelDescriptor{
	ID:                  Channel,
	Priority:            1,  // peer discovery is high priority
	SendQueueCapacity:   20, // more than enough active conns
	RecvMessageCapacity: maxMsgSize,
}

// Reactor wraps the logic for the peer exchange protocol
type Reactor struct {
	// This embed and the usage of "services"
	// like the peer discovery reactor highlight the
	// flipped design of the p2p package.
	// The peer exchange service needs to be instantiated _outside_
	// the p2p module, because of this flipped design.
	// Peers communicate with each other through Reactor channels,
	// which are instantiated outside the p2p module
	p2p.BaseReactor

	ctx      context.Context
	cancelFn context.CancelFunc

	discoveryInterval time.Duration

	// store persists discovered peers to disk.
	store *Store

	// requested holds the connections sent a Request they have not answered
	// yet, by peer ID. A Response is taken only from one of them, once
	requested    map[types.ID]p2p.PeerConn
	requestedMux sync.Mutex
}

// NewReactor creates a new peer discovery reactor.
// The store is used to persist discovered peers across restarts.
func NewReactor(store *Store, opts ...Option) *Reactor {
	ctx, cancelFn := context.WithCancel(context.Background())

	r := &Reactor{
		ctx:               ctx,
		cancelFn:          cancelFn,
		discoveryInterval: discoveryInterval,
		store:             store,
		requested:         make(map[types.ID]p2p.PeerConn),
	}

	r.BaseReactor = *p2p.NewBaseReactor("Reactor", r)

	// Apply the options
	for _, opt := range opts {
		opt(r)
	}

	return r
}

// OnStart runs the peer discovery protocol
func (r *Reactor) OnStart() error {
	// Dial peers loaded from the persistent store.
	// This allows the node to reconnect to previously discovered peers
	// without going through the full discovery process again.
	r.dialPersistedPeers()

	go func() {
		ticker := time.NewTicker(r.discoveryInterval)
		defer ticker.Stop()

		for {
			select {
			case <-r.ctx.Done():
				r.Logger.Debug("discovery service stopped")

				return
			case <-ticker.C:
				// Run the discovery protocol //

				// Grab a random peer, and engage
				// them for peer discovery
				peers := r.Switch.Peers().List()

				if len(peers) == 0 {
					// No discovery to run
					continue
				}

				// Keep the mark of every peer the node dialed and still holds
				for _, p := range peers {
					if p.IsOutbound() {
						r.store.MarkConnected(p.SocketAddr())
					}
				}

				// Generate a random peer index
				randomPeer, _ := rand.Int(
					rand.Reader,
					big.NewInt(int64(len(peers))),
				)

				// Request peers, async
				go r.requestPeers(peers[randomPeer.Int64()])

				// Persist any newly discovered peers to disk.
				// Save is a no-op when the store hasn't changed.
				if err := r.store.Save(); err != nil {
					r.Logger.Error("unable to save peer store", "err", err)
				}
			}
		}
	}()

	return nil
}

// dialPersistedPeers loads peers from the store and queues them for dialing
func (r *Reactor) dialPersistedPeers() {
	peers := r.store.GetPeers()
	if len(peers) == 0 {
		return
	}

	r.Logger.Info("dialing persisted peers", "count", len(peers))

	r.Switch.DialPeers(peers...)
}

// OnStop stops the peer discovery protocol
func (r *Reactor) OnStop() {
	r.cancelFn()

	// Flush the peer store to disk so discovered peers survive a restart
	if err := r.store.Flush(); err != nil {
		r.Logger.Error("unable to save peer store", "err", err)
	}
}

// AddPeer records a newly dialed peer's address as connected in the store, and
// requests its peer set, so a fresh connection contributes addresses
// immediately instead of waiting for the random discovery tick to select it
func (r *Reactor) AddPeer(peer p2p.PeerConn) {
	if !peer.IsOutbound() {
		// Inbound peers are not solicited: we did not choose them,
		// and they are their own source
		return
	}

	// The node dialed this address, and the peer proved its ID on it
	r.store.MarkConnected(peer.SocketAddr())

	go r.requestPeers(peer)
}

// RemovePeer forgets a Request the departing connection has not answered
func (r *Reactor) RemovePeer(peer p2p.PeerConn, _ any) {
	r.takeRequested(peer)
}

// requestPeers requests the peer set from the given peer
func (r *Reactor) requestPeers(peer p2p.PeerConn) {
	// Initiate peer discovery
	r.Logger.Debug("running peer discovery", "peer", peer.ID())

	// Prepare the request
	// (empty, as it's a notification)
	req := &Request{}

	reqBytes, err := amino.MarshalAny(req)
	if err != nil {
		r.Logger.Error("unable to marshal discovery request", "err", err)

		return
	}

	// Expect the answer before sending, so a fast one is not taken for
	// unsolicited
	r.requestedMux.Lock()
	r.requested[peer.ID()] = peer
	r.requestedMux.Unlock()

	// Send the request
	if !peer.Send(Channel, reqBytes) {
		r.Logger.Warn("unable to send discovery request", "peer", peer.ID())

		// A stopped peer fails here, and may already be past RemovePeer
		r.takeRequested(peer)
	}
}

// GetChannels returns the channels associated with peer discovery
func (r *Reactor) GetChannels() []*conn.ChannelDescriptor {
	return []*conn.ChannelDescriptor{descriptor}
}

// Receive handles incoming messages for the peer discovery reactor
func (r *Reactor) Receive(chID byte, peer p2p.PeerConn, msgBytes []byte) {
	r.Logger.Debug(
		"received message",
		"peerID", peer.ID(),
		"chID", chID,
	)

	// Unmarshal the message. No honest peer sends one that fails here or in
	// validation, so the peer is stopped
	msg, err := decodeMsg(msgBytes)
	if err != nil {
		r.Logger.Error("unable to unmarshal discovery message", "bytes", len(msgBytes), "err", err)
		r.Switch.StopPeerForError(peer, err)

		return
	}

	// Validate the message
	if err := msg.ValidateBasic(); err != nil {
		r.Logger.Warn("unable to validate discovery message", "type", fmt.Sprintf("%T", msg), "err", err)
		r.Switch.StopPeerForError(peer, err)

		return
	}

	switch msg := msg.(type) {
	case *Request:
		if err := r.handleDiscoveryRequest(peer); err != nil {
			r.Logger.Warn("unable to handle discovery request", "err", err)
		}
	case *Response:
		// Take only the answer to a Request this node sent, once. Every
		// address in it reaches the store and the dial queue, so a peer
		// sending them unasked would fill both at the rate it can send
		if !r.takeRequested(peer) {
			r.Logger.Debug("dropping unsolicited discovery response", "peer", peer.ID())

			return
		}

		// Persist the discovered peers so they survive a restart
		r.store.AddPeers(msg.Peers...)

		// Make the peers available for dialing on the switch
		r.Switch.DialPeersSharedBy(peer, msg.Peers...)
	}
}

// takeRequested returns a flag indicating if the connection was sent a
// Request it had not answered yet, and marks it answered. Another connection
// of the same peer ID, one being replaced, leaves the entry alone
func (r *Reactor) takeRequested(peer p2p.PeerConn) bool {
	r.requestedMux.Lock()
	defer r.requestedMux.Unlock()

	if r.requested[peer.ID()] != peer {
		return false
	}

	delete(r.requested, peer.ID())

	return true
}

// handleDiscoveryRequest prepares a peer list that can be shared
// with the peer requesting discovery
func (r *Reactor) handleDiscoveryRequest(peer p2p.PeerConn) error {
	var (
		localPeers = r.Switch.Peers().List()
		peers      = make([]*types.NetAddress, 0, len(localPeers))
	)

	// Exclude the private peers from being shared,
	// as well as peers who are not dialable
	localPeers = slices.DeleteFunc(localPeers, func(p p2p.PeerConn) bool {
		var (
			// Private peers are peers whose information is kept private to the node
			privatePeer = p.IsPrivate()
			// The reason we don't validate the net address with .Routable()
			// is because of legacy logic that supports local loopbacks as advertised
			// peer addresses. Introducing a .Routable() constraint will filter all
			// local loopback addresses shared by peers, and will cause local deployments
			// (and unit test deployments) to break and require additional setup
			invalidDialAddress = p.NodeInfo().DialAddress().Validate() != nil
		)

		return privatePeer || invalidDialAddress
	})

	// Check if there is anything to share,
	// to avoid useless traffic
	if len(localPeers) == 0 {
		r.Logger.Warn("no peers to share in discovery request")

		return nil
	}

	// Shuffle and limit the peers shared
	shufflePeers(localPeers)

	if len(localPeers) > maxPeersShared {
		localPeers = localPeers[:maxPeersShared]
	}

	for _, p := range localPeers {
		// Make sure only routable peers are shared
		peers = append(peers, p.NodeInfo().DialAddress())
	}

	// Create the response, and marshal
	// it to Amino binary
	resp := &Response{
		Peers: peers,
	}

	preparedResp, err := amino.MarshalAny(resp)
	if err != nil {
		return fmt.Errorf("unable to marshal discovery response, %w", err)
	}

	// Receive must keep reading pings even when the shared send budget is full.
	if !peer.TrySend(Channel, preparedResp) {
		return fmt.Errorf("unable to send discovery response to peer %s", peer.ID())
	}

	return nil
}

// shufflePeers shuffles the peer list in-place
func shufflePeers(peers []p2p.PeerConn) {
	for i := len(peers) - 1; i > 0; i-- {
		jBig, _ := rand.Int(rand.Reader, big.NewInt(int64(i+1)))

		j := int(jBig.Int64())

		// Swap elements
		peers[i], peers[j] = peers[j], peers[i]
	}
}
