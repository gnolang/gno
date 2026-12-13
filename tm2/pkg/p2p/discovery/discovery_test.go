package discovery

import (
	"net"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/p2p"
	"github.com/gnolang/gno/tm2/pkg/p2p/mock"
	"github.com/gnolang/gno/tm2/pkg/p2p/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestStore creates an empty peer store backed by a temp file.
func newTestStore(t *testing.T) *Store {
	t.Helper()

	s, err := NewStore(filepath.Join(t.TempDir(), peerStoreFile), types.NetAddress{})
	require.NoError(t, err)

	return s
}

func TestReactor_DiscoveryRequest(t *testing.T) {
	t.Parallel()

	var (
		notifCh = make(chan struct{}, 1)

		capturedSend []byte

		mockPeer = &mock.Peer{
			SendFn: func(chID byte, data []byte) bool {
				require.Equal(t, Channel, chID)

				capturedSend = data

				notifCh <- struct{}{}

				return true
			},
		}

		ps = &mockPeerSet{
			listFn: func() []p2p.PeerConn {
				return []p2p.PeerConn{mockPeer}
			},
		}

		mockSwitch = &mockSwitch{
			peersFn: func() p2p.PeerSet {
				return ps
			},
		}
	)

	r := NewReactor(
		newTestStore(t),
		WithDiscoveryInterval(10*time.Millisecond),
	)

	// Set the mock switch
	r.SetSwitch(mockSwitch)

	// Start the discovery service
	require.NoError(t, r.Start())
	t.Cleanup(func() {
		require.NoError(t, r.Stop())
	})

	select {
	case <-notifCh:
	case <-time.After(5 * time.Second):
	}

	// Make sure the adequate message was captured
	require.NotNil(t, capturedSend)

	// Parse the message
	var msg Message

	require.NoError(t, amino.Unmarshal(capturedSend, &msg))

	// Make sure the base message is valid
	require.NoError(t, msg.ValidateBasic())

	_, ok := msg.(*Request)

	require.True(t, ok)
}

func TestReactor_AddPeer(t *testing.T) {
	t.Parallel()

	t.Run("outbound peer is asked for peers", func(t *testing.T) {
		t.Parallel()

		var (
			notifCh = make(chan []byte, 1)

			mockPeer = &mock.Peer{
				IsOutboundFn: func() bool {
					return true
				},
				SendFn: func(chID byte, data []byte) bool {
					require.Equal(t, Channel, chID)

					notifCh <- data

					return true
				},
			}
		)

		r := NewReactor(newTestStore(t))

		r.AddPeer(mockPeer)

		var captured []byte

		select {
		case captured = <-notifCh:
		case <-time.After(5 * time.Second):
			t.Fatal("outbound peer was not asked for peers")
		}

		// Parse the message
		var msg Message

		require.NoError(t, amino.Unmarshal(captured, &msg))
		require.NoError(t, msg.ValidateBasic())

		_, ok := msg.(*Request)

		require.True(t, ok)
	})

	t.Run("outbound peer address marked connected", func(t *testing.T) {
		t.Parallel()

		var (
			store = newTestStore(t)
			peer  = mock.GeneratePeers(t, 1)[0]
		)

		peer.IsOutboundFn = func() bool { return true }
		peer.SendFn = func(byte, []byte) bool { return true }

		store.AddPeers(peer.SocketAddr())

		NewReactor(store).AddPeer(peer)

		store.mtx.RLock()
		defer store.mtx.RUnlock()

		assert.False(t, store.peers[peer.SocketAddr().String()].LastConnected.IsZero())
	})

	t.Run("inbound peer address not marked connected", func(t *testing.T) {
		t.Parallel()

		var (
			store = newTestStore(t)
			peer  = mock.GeneratePeers(t, 1)[0]
		)

		peer.IsOutboundFn = func() bool { return false }

		store.AddPeers(peer.SocketAddr())

		NewReactor(store).AddPeer(peer)

		store.mtx.RLock()
		defer store.mtx.RUnlock()

		assert.True(t, store.peers[peer.SocketAddr().String()].LastConnected.IsZero())
	})

	t.Run("inbound peer is not asked for peers", func(t *testing.T) {
		t.Parallel()

		var (
			notifCh = make(chan struct{}, 1)

			mockPeer = &mock.Peer{
				IsOutboundFn: func() bool {
					return false
				},
				SendFn: func(_ byte, _ []byte) bool {
					notifCh <- struct{}{}

					return true
				},
			}
		)

		r := NewReactor(newTestStore(t))

		r.AddPeer(mockPeer)

		select {
		case <-notifCh:
			t.Fatal("inbound peer was asked for peers")
		case <-time.After(100 * time.Millisecond):
		}
	})
}

func TestReactor_DiscoveryRound_MarksHeldPeers(t *testing.T) {
	t.Parallel()

	var (
		store = newTestStore(t)
		peers = mock.GeneratePeers(t, 2)

		// The inbound peer is listed first, so a round reaches it before the
		// outbound one
		inbound, outbound = peers[0], peers[1]
	)

	inbound.IsOutboundFn = func() bool { return false }
	outbound.IsOutboundFn = func() bool { return true }

	for _, p := range peers {
		p.SendFn = func(byte, []byte) bool { return true }
	}

	// Both addresses were connected to longer ago than the mark lasts
	store.AddPeers(inbound.SocketAddr(), outbound.SocketAddr())

	store.mtx.Lock()
	for _, p := range peers {
		store.peers[p.SocketAddr().String()].LastConnected = time.Now().Add(-connectedExpiry - time.Minute)
	}
	store.mtx.Unlock()

	marked := func(p *mock.Peer) bool {
		store.mtx.RLock()
		defer store.mtx.RUnlock()

		return time.Since(store.peers[p.SocketAddr().String()].LastConnected) < connectedExpiry
	}

	r := NewReactor(store, WithDiscoveryInterval(10*time.Millisecond))
	r.SetSwitch(&mockSwitch{
		peersFn: func() p2p.PeerSet {
			return &mockPeerSet{
				listFn: func() []p2p.PeerConn {
					return []p2p.PeerConn{inbound, outbound}
				},
			}
		},
	})

	require.NoError(t, r.Start())
	t.Cleanup(func() {
		require.NoError(t, r.Stop())
	})

	require.Eventually(t, func() bool { return marked(outbound) }, 5*time.Second, 10*time.Millisecond)
	assert.False(t, marked(inbound))
}

func TestReactor_DiscoveryResponse(t *testing.T) {
	t.Parallel()

	t.Run("full send budget does not block receive", func(t *testing.T) {
		t.Parallel()

		peer := mock.GeneratePeers(t, 1)[0]
		peer.SendFn = func(byte, []byte) bool {
			t.Fatal("Receive used blocking Send")
			return false
		}
		attempts := 0
		peer.TrySendFn = func(chID byte, data []byte) bool {
			require.Equal(t, Channel, chID)
			var msg Message
			require.NoError(t, amino.UnmarshalAny(data, &msg))
			require.IsType(t, &Response{}, msg)
			attempts++
			return false // The shared byte budget or channel queue is full.
		}

		r := NewReactor(newTestStore(t))
		r.SetSwitch(&mockSwitch{
			peersFn: func() p2p.PeerSet {
				return &mockPeerSet{listFn: func() []p2p.PeerConn {
					return []p2p.PeerConn{peer}
				}}
			},
		})

		r.Receive(Channel, peer, amino.MustMarshalAny(&Request{}))
		require.Equal(t, 1, attempts)
	})

	t.Run("discovery request received", func(t *testing.T) {
		t.Parallel()

		var (
			peers   = mock.GeneratePeers(t, 50)
			notifCh = make(chan struct{}, 1)

			capturedSend []byte

			mockPeer = &mock.Peer{
				TrySendFn: func(chID byte, data []byte) bool {
					require.Equal(t, Channel, chID)

					capturedSend = data

					notifCh <- struct{}{}

					return true
				},
			}

			ps = &mockPeerSet{
				listFn: func() []p2p.PeerConn {
					listed := make([]p2p.PeerConn, 0, len(peers))

					for _, peer := range peers {
						listed = append(listed, peer)
					}

					return listed
				},
				numInboundFn: func() uint64 {
					return uint64(len(peers))
				},
			}

			mockSwitch = &mockSwitch{
				peersFn: func() p2p.PeerSet {
					return ps
				},
			}
		)

		r := NewReactor(
			newTestStore(t),
			WithDiscoveryInterval(10*time.Millisecond),
		)

		// Set the mock switch
		r.SetSwitch(mockSwitch)

		// Prepare the message
		req := &Request{}

		preparedReq, err := amino.MarshalAny(req)
		require.NoError(t, err)

		// Receive the message
		r.Receive(Channel, mockPeer, preparedReq)

		select {
		case <-notifCh:
		case <-time.After(5 * time.Second):
		}

		// Make sure the adequate message was captured
		require.NotNil(t, capturedSend)

		// Parse the message
		var msg Message

		require.NoError(t, amino.Unmarshal(capturedSend, &msg))

		// Make sure the base message is valid
		require.NoError(t, msg.ValidateBasic())

		resp, ok := msg.(*Response)
		require.True(t, ok)

		// Make sure the peers are valid
		require.Len(t, resp.Peers, maxPeersShared)

		require.True(t, slices.ContainsFunc(resp.Peers, func(addr *types.NetAddress) bool {
			for _, localP := range peers {
				if localP.NodeInfo().DialAddress().Equals(*addr) {
					return true
				}
			}

			return false
		}))
	})

	t.Run("empty peers on discover", func(t *testing.T) {
		t.Parallel()

		var (
			capturedSend []byte

			mockPeer = &mock.Peer{
				TrySendFn: func(chID byte, data []byte) bool {
					require.Equal(t, Channel, chID)

					capturedSend = data

					return true
				},
			}

			ps = &mockPeerSet{
				listFn: func() []p2p.PeerConn {
					return make([]p2p.PeerConn, 0)
				},
			}

			mockSwitch = &mockSwitch{
				peersFn: func() p2p.PeerSet {
					return ps
				},
			}
		)

		r := NewReactor(
			newTestStore(t),
			WithDiscoveryInterval(10*time.Millisecond),
		)

		// Set the mock switch
		r.SetSwitch(mockSwitch)

		// Prepare the message
		req := &Request{}

		preparedReq, err := amino.MarshalAny(req)
		require.NoError(t, err)

		// Receive the message
		r.Receive(Channel, mockPeer, preparedReq)

		// Make sure no message was captured
		assert.Nil(t, capturedSend)
	})

	t.Run("private peers not shared", func(t *testing.T) {
		t.Parallel()

		var (
			publicPeers  = 1
			privatePeers = 50

			peers   = mock.GeneratePeers(t, publicPeers+privatePeers)
			notifCh = make(chan struct{}, 1)

			capturedSend []byte

			mockPeer = &mock.Peer{
				TrySendFn: func(chID byte, data []byte) bool {
					require.Equal(t, Channel, chID)

					capturedSend = data

					notifCh <- struct{}{}

					return true
				},
			}

			ps = &mockPeerSet{
				listFn: func() []p2p.PeerConn {
					listed := make([]p2p.PeerConn, 0, len(peers))

					for _, peer := range peers {
						listed = append(listed, peer)
					}

					return listed
				},
				numInboundFn: func() uint64 {
					return uint64(len(peers))
				},
			}

			mockSwitch = &mockSwitch{
				peersFn: func() p2p.PeerSet {
					return ps
				},
			}
		)

		// Mark all except the last X peers as private
		for _, peer := range peers[:privatePeers] {
			peer.IsPrivateFn = func() bool {
				return true
			}
		}

		r := NewReactor(
			newTestStore(t),
			WithDiscoveryInterval(10*time.Millisecond),
		)

		// Set the mock switch
		r.SetSwitch(mockSwitch)

		// Prepare the message
		req := &Request{}

		preparedReq, err := amino.MarshalAny(req)
		require.NoError(t, err)

		// Receive the message
		r.Receive(Channel, mockPeer, preparedReq)

		select {
		case <-notifCh:
		case <-time.After(5 * time.Second):
		}

		// Make sure the adequate message was captured
		require.NotNil(t, capturedSend)

		// Parse the message
		var msg Message

		require.NoError(t, amino.Unmarshal(capturedSend, &msg))

		// Make sure the base message is valid
		require.NoError(t, msg.ValidateBasic())

		resp, ok := msg.(*Response)
		require.True(t, ok)

		// Make sure the peers are valid
		require.Len(t, resp.Peers, publicPeers)

		require.True(t, slices.ContainsFunc(resp.Peers, func(addr *types.NetAddress) bool {
			for _, localP := range peers {
				if localP.NodeInfo().DialAddress().Equals(*addr) {
					return true
				}
			}

			return false
		}))
	})

	t.Run("peer response received", func(t *testing.T) {
		t.Parallel()

		var (
			// The most peers one response may carry
			peers   = mock.GeneratePeers(t, maxPeersShared)
			notifCh = make(chan struct{}, 1)

			capturedDials  []*types.NetAddress
			capturedSource p2p.PeerConn

			ps = &mockPeerSet{
				listFn: func() []p2p.PeerConn {
					listed := make([]p2p.PeerConn, 0, len(peers))

					for _, peer := range peers {
						listed = append(listed, peer)
					}

					return listed
				},
				numInboundFn: func() uint64 {
					return uint64(len(peers))
				},
			}

			mockSwitch = &mockSwitch{
				peersFn: func() p2p.PeerSet {
					return ps
				},
				dialPeersSharedByFn: func(source p2p.PeerConn, addresses ...*types.NetAddress) {
					capturedSource = source
					capturedDials = append(capturedDials, addresses...)

					notifCh <- struct{}{}
				},
			}
		)

		r := NewReactor(
			newTestStore(t),
			WithDiscoveryInterval(10*time.Millisecond),
		)

		// Set the mock switch
		r.SetSwitch(mockSwitch)

		// Prepare the addresses
		peerAddrs := make([]*types.NetAddress, 0, len(peers))

		for _, p := range peers {
			peerAddrs = append(peerAddrs, p.NodeInfo().DialAddress())
		}

		// Prepare the message
		req := &Response{
			Peers: peerAddrs,
		}

		preparedReq, err := amino.MarshalAny(req)
		require.NoError(t, err)

		// Receive the message, in answer to a request
		sender := newRequestedPeer(t, r)
		r.Receive(Channel, sender, preparedReq)

		select {
		case <-notifCh:
		case <-time.After(5 * time.Second):
		}

		// Make sure the correct peers were dialed, as shared by the sender
		assert.Equal(t, capturedDials, peerAddrs)
		assert.Same(t, sender, capturedSource)
	})

	t.Run("invalid peer response received", func(t *testing.T) {
		t.Parallel()

		var (
			peers = mock.GeneratePeers(t, 50)

			dialCalls int

			ps = &mockPeerSet{
				listFn: func() []p2p.PeerConn {
					listed := make([]p2p.PeerConn, 0, len(peers))

					for _, peer := range peers {
						listed = append(listed, peer)
					}

					return listed
				},
				numInboundFn: func() uint64 {
					return uint64(len(peers))
				},
			}

			mockSwitch = &mockSwitch{
				peersFn: func() p2p.PeerSet {
					return ps
				},
				dialPeersSharedByFn: func(_ p2p.PeerConn, _ ...*types.NetAddress) {
					dialCalls++
				},
			}
		)

		r := NewReactor(
			newTestStore(t),
			WithDiscoveryInterval(10*time.Millisecond),
		)

		// Set the mock switch
		r.SetSwitch(mockSwitch)

		// Valid addresses, one more than a response may carry
		req := &Response{
			Peers: generateNetAddrs(t, maxPeersShared+1),
		}

		preparedReq, err := amino.MarshalAny(req)
		require.NoError(t, err)

		// Receive the message, in answer to a request
		r.Receive(Channel, newRequestedPeer(t, r), preparedReq)

		// Make sure no peers were dialed
		assert.Zero(t, dialCalls)
	})
}

func TestReactor_Store_PersistsDiscoveredPeers(t *testing.T) {
	t.Parallel()

	var (
		peers = mock.GeneratePeers(t, 5)

		storePath = filepath.Join(t.TempDir(), peerStoreFile)

		ps = &mockPeerSet{
			listFn: func() []p2p.PeerConn {
				return make([]p2p.PeerConn, 0)
			},
		}

		mockSwitch = &mockSwitch{
			peersFn: func() p2p.PeerSet {
				return ps
			},
		}
	)

	store, err := NewStore(storePath, types.NetAddress{})
	require.NoError(t, err)

	r := NewReactor(
		store,
		WithDiscoveryInterval(time.Hour), // avoid background discovery
	)

	r.SetSwitch(mockSwitch)

	// Prepare the discovered peer addresses
	peerAddrs := make([]*types.NetAddress, 0, len(peers))
	for _, p := range peers {
		peerAddrs = append(peerAddrs, p.NodeInfo().DialAddress())
	}

	// Prepare and send a discovery Response
	resp := &Response{Peers: peerAddrs}

	preparedResp, err := amino.MarshalAny(resp)
	require.NoError(t, err)

	r.Receive(Channel, newRequestedPeer(t, r), preparedResp)

	// The store should now contain all discovered peers
	assert.Equal(t, len(peers), store.Size())

	// Stopping the reactor should flush to disk
	r.OnStop()

	// Reload the store from disk and verify persistence
	reloaded, err := NewStore(storePath, types.NetAddress{})
	require.NoError(t, err)

	assert.Equal(t, len(peers), reloaded.Size())
}

func TestReactor_Store_DialsPersistedPeersOnStart(t *testing.T) {
	t.Parallel()

	var (
		peers = mock.GeneratePeers(t, 5)

		storePath = filepath.Join(t.TempDir(), peerStoreFile)

		notifCh = make(chan struct{}, 1)

		ps = &mockPeerSet{
			listFn: func() []p2p.PeerConn {
				return make([]p2p.PeerConn, 0)
			},
		}

		capturedDials []*types.NetAddress

		mockSwitch = &mockSwitch{
			peersFn: func() p2p.PeerSet {
				return ps
			},
			dialPeersFn: func(addresses ...*types.NetAddress) {
				capturedDials = append(capturedDials, addresses...)

				notifCh <- struct{}{}
			},
		}
	)

	// Pre-populate the store with discovered peers
	store, err := NewStore(storePath, types.NetAddress{})
	require.NoError(t, err)

	peerAddrs := make([]*types.NetAddress, 0, len(peers))
	for _, p := range peers {
		peerAddrs = append(peerAddrs, p.NodeInfo().DialAddress())
	}

	store.AddPeers(peerAddrs...)

	// The one peer the node connected to is dialed first
	held := peerAddrs[len(peerAddrs)-1]
	store.MarkConnected(held)

	require.NoError(t, store.Save())

	// Create a fresh store that loads from disk
	loadedStore, err := NewStore(storePath, types.NetAddress{})
	require.NoError(t, err)
	require.Equal(t, len(peers), loadedStore.Size())

	r := NewReactor(
		loadedStore,
		WithDiscoveryInterval(time.Hour), // avoid background discovery
	)

	r.SetSwitch(mockSwitch)

	// OnStart should dial the persisted peers
	require.NoError(t, r.OnStart())
	t.Cleanup(func() {
		r.OnStop()
	})

	select {
	case <-notifCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for persisted peers to be dialed")
	}

	// All persisted peers should have been dialed
	require.Len(t, capturedDials, len(peers))
	assert.Equal(t, held.String(), capturedDials[0].String())
}

func TestReactor_Store_OnStopWritesRenewedMarks(t *testing.T) {
	t.Parallel()

	var (
		addrs       = generateNetAddrs(t, 2)
		held, other = addrs[0], addrs[1]

		storePath = filepath.Join(t.TempDir(), peerStoreFile)
	)

	store, err := NewStore(storePath, types.NetAddress{})
	require.NoError(t, err)

	store.AddPeers(held, other)

	// On disk, other was held more recently
	now := time.Now()
	setLastConnected(t, store, other, now.Add(-time.Hour))
	setLastConnected(t, store, held, now.Add(-2*time.Hour))
	require.NoError(t, store.Flush())

	// The discovery round renews held, which a save alone would not write
	setLastConnected(t, store, held, now)
	require.False(t, store.dirty)

	r := NewReactor(
		store,
		WithDiscoveryInterval(time.Hour), // avoid background discovery
	)

	r.OnStop()

	reloaded, err := NewStore(storePath, types.NetAddress{})
	require.NoError(t, err)

	assert.Equal(t, held.String(), reloaded.GetPeers()[0].String())
}

// newRequestedPeer returns a peer the reactor has sent a discovery Request
func newRequestedPeer(t *testing.T, r *Reactor) *mock.Peer {
	t.Helper()

	peer := mock.GeneratePeers(t, 1)[0]
	peer.SendFn = func(byte, []byte) bool { return true }

	r.requestPeers(peer)

	return peer
}

// newTestResponse returns a marshalled Response carrying the given number
// of fresh peer addresses
func newTestResponse(t *testing.T, count int) []byte {
	t.Helper()

	peers := mock.GeneratePeers(t, count)
	addrs := make([]*types.NetAddress, 0, count)

	for _, p := range peers {
		addrs = append(addrs, p.NodeInfo().DialAddress())
	}

	msg, err := amino.MarshalAny(&Response{Peers: addrs})
	require.NoError(t, err)

	return msg
}

func TestReactor_UnsolicitedResponse(t *testing.T) {
	t.Parallel()

	// newReactor returns a reactor over a store already holding 1000 peers,
	// and the count of addresses it hands to the switch for dialing
	newReactor := func(t *testing.T) (*Reactor, *Store, *int) {
		t.Helper()

		store := newTestStore(t)
		for i := range defaultMaxPeers {
			store.AddPeers(generateTestAddress(t, "10.0.0.1", uint16(20000+i)))
		}

		var (
			dialed int

			ps = &mockPeerSet{
				listFn: func() []p2p.PeerConn { return nil },
			}
		)

		r := NewReactor(store, WithDiscoveryInterval(time.Hour))
		r.SetSwitch(&mockSwitch{
			peersFn:             func() p2p.PeerSet { return ps },
			dialPeersSharedByFn: func(_ p2p.PeerConn, addrs ...*types.NetAddress) { dialed += len(addrs) },
		})

		return r, store, &dialed
	}

	// unchanged returns the number of the store's first 1000 peers it still holds
	unchanged := func(t *testing.T, store *Store) int {
		t.Helper()

		count := 0

		for _, addr := range store.GetPeers() {
			if addr.IP.Equal(net.ParseIP("10.0.0.1")) {
				count++
			}
		}

		return count
	}

	t.Run("response nobody asked for dropped", func(t *testing.T) {
		t.Parallel()

		r, store, dialed := newReactor(t)
		sender := mock.GeneratePeers(t, 1)[0]

		// Enough full responses to replace every stored peer
		for range defaultMaxPeers/maxPeersShared + 1 {
			r.Receive(Channel, sender, newTestResponse(t, maxPeersShared))
		}

		assert.Equal(t, defaultMaxPeers, unchanged(t, store))
		assert.Zero(t, *dialed)
	})

	t.Run("one response taken per request", func(t *testing.T) {
		t.Parallel()

		r, store, dialed := newReactor(t)
		sender := newRequestedPeer(t, r)

		for range 3 {
			r.Receive(Channel, sender, newTestResponse(t, maxPeersShared))
		}

		assert.Equal(t, defaultMaxPeers-maxPeersShared, unchanged(t, store))
		assert.Equal(t, maxPeersShared, *dialed)
	})

	t.Run("request that failed to send expects no answer", func(t *testing.T) {
		t.Parallel()

		r, store, dialed := newReactor(t)

		// A stopped peer refuses the send
		sender := mock.GeneratePeers(t, 1)[0]
		sender.SendFn = func(byte, []byte) bool { return false }

		r.requestPeers(sender)
		r.Receive(Channel, sender, newTestResponse(t, maxPeersShared))

		assert.Equal(t, defaultMaxPeers, unchanged(t, store))
		assert.Zero(t, *dialed)
	})

	t.Run("answer arriving before the send returns taken", func(t *testing.T) {
		t.Parallel()

		r, store, dialed := newReactor(t)

		sender := mock.GeneratePeers(t, 1)[0]
		sender.SendFn = func(byte, []byte) bool {
			r.Receive(Channel, sender, newTestResponse(t, maxPeersShared))

			return true
		}

		r.requestPeers(sender)

		assert.Equal(t, defaultMaxPeers-maxPeersShared, unchanged(t, store))
		assert.Equal(t, maxPeersShared, *dialed)
	})

	t.Run("replaced connection leaves the request in place", func(t *testing.T) {
		t.Parallel()

		r, store, dialed := newReactor(t)
		sender := newRequestedPeer(t, r)

		// The connection being replaced shares the peer ID, and goes after
		// the kept one was asked
		replaced := &mock.Peer{IDFn: sender.IDFn}
		r.RemovePeer(replaced, nil)

		r.Receive(Channel, sender, newTestResponse(t, maxPeersShared))

		assert.Equal(t, defaultMaxPeers-maxPeersShared, unchanged(t, store))
		assert.Equal(t, maxPeersShared, *dialed)
	})

	t.Run("request to a departed peer forgotten", func(t *testing.T) {
		t.Parallel()

		r, store, dialed := newReactor(t)
		sender := newRequestedPeer(t, r)

		r.RemovePeer(sender, nil)
		r.Receive(Channel, sender, newTestResponse(t, maxPeersShared))

		assert.Equal(t, defaultMaxPeers, unchanged(t, store))
		assert.Zero(t, *dialed)
	})
}
