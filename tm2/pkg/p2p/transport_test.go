package p2p

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/p2p/conn"
	"github.com/gnolang/gno/tm2/pkg/p2p/types"
	"github.com/gnolang/gno/tm2/pkg/versionset"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// advertisedElsewhere returns the address of the same peer on another IP,
// as another node could advertise it
func advertisedElsewhere(addr *types.NetAddress) *types.NetAddress {
	return &types.NetAddress{
		ID:   addr.ID,
		IP:   net.ParseIP("203.0.113.7"),
		Port: addr.Port,
	}
}

// generateNetAddr generates dummy net addresses
func generateNetAddr(t *testing.T, count int) []*types.NetAddress {
	t.Helper()

	addrs := make([]*types.NetAddress, 0, count)

	for range count {
		key := types.GenerateNodeKey()

		// Grab a random port
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)

		addr, err := types.NewNetAddress(key.ID(), ln.Addr())
		require.NoError(t, err)

		addrs = append(addrs, addr)
	}

	return addrs
}

func TestMultiplexTransport_NetAddress(t *testing.T) {
	t.Parallel()

	t.Run("transport not active", func(t *testing.T) {
		t.Parallel()

		var (
			ni     = types.NodeInfo{}
			nk     = types.NodeKey{}
			mCfg   = conn.DefaultMConnConfig()
			logger = log.NewNoopLogger()
		)

		transport := NewMultiplexTransport(ni, nk, mCfg, logger)
		addr := transport.NetAddress()

		assert.Error(t, addr.Validate())
	})

	t.Run("active transport on random port", func(t *testing.T) {
		t.Parallel()

		var (
			ni     = types.NodeInfo{}
			nk     = types.NodeKey{}
			mCfg   = conn.DefaultMConnConfig()
			logger = log.NewNoopLogger()
			addr   = generateNetAddr(t, 1)[0]
		)

		addr.Port = 0 // random port

		transport := NewMultiplexTransport(ni, nk, mCfg, logger)

		require.NoError(t, transport.Listen(*addr))
		defer func() {
			require.NoError(t, transport.Close())
		}()

		netAddr := transport.NetAddress()
		assert.False(t, netAddr.Equals(*addr))
		assert.NoError(t, netAddr.Validate())
	})

	t.Run("active transport on specific port", func(t *testing.T) {
		t.Parallel()

		var (
			ni     = types.NodeInfo{}
			nk     = types.NodeKey{}
			mCfg   = conn.DefaultMConnConfig()
			logger = log.NewNoopLogger()
			addr   = generateNetAddr(t, 1)[0]
		)

		addr.Port = 4123 // specific port

		transport := NewMultiplexTransport(ni, nk, mCfg, logger)

		require.NoError(t, transport.Listen(*addr))
		defer func() {
			require.NoError(t, transport.Close())
		}()

		netAddr := transport.NetAddress()
		assert.True(t, netAddr.Equals(*addr))
		assert.NoError(t, netAddr.Validate())
	})
}

func TestMultiplexTransport_Accept(t *testing.T) {
	t.Parallel()

	t.Run("inactive transport", func(t *testing.T) {
		t.Parallel()

		var (
			ni     = types.NodeInfo{}
			nk     = types.NodeKey{}
			mCfg   = conn.DefaultMConnConfig()
			logger = log.NewNoopLogger()
		)

		transport := NewMultiplexTransport(ni, nk, mCfg, logger)

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		p, err := transport.Accept(ctx, nil)
		assert.Nil(t, p)
		assert.ErrorIs(t, err, context.DeadlineExceeded)
	})

	t.Run("transport closed", func(t *testing.T) {
		t.Parallel()

		var (
			ni     = types.NodeInfo{}
			nk     = types.NodeKey{}
			mCfg   = conn.DefaultMConnConfig()
			logger = log.NewNoopLogger()
			addr   = generateNetAddr(t, 1)[0]
		)

		addr.Port = 0

		transport := NewMultiplexTransport(ni, nk, mCfg, logger)

		// Start the transport
		require.NoError(t, transport.Listen(*addr))

		// Stop the transport
		require.NoError(t, transport.Close())

		p, err := transport.Accept(context.Background(), nil)

		assert.Nil(t, p)
		assert.ErrorIs(
			t,
			err,
			errTransportClosed,
		)
	})

	t.Run("context canceled", func(t *testing.T) {
		t.Parallel()

		var (
			ni     = types.NodeInfo{}
			nk     = types.NodeKey{}
			mCfg   = conn.DefaultMConnConfig()
			logger = log.NewNoopLogger()
			addr   = generateNetAddr(t, 1)[0]
		)

		addr.Port = 0

		transport := NewMultiplexTransport(ni, nk, mCfg, logger)

		// Start the transport
		require.NoError(t, transport.Listen(*addr))

		ctx, cancelFn := context.WithCancel(context.Background())
		cancelFn()

		p, err := transport.Accept(ctx, nil)

		assert.Nil(t, p)
		assert.ErrorIs(
			t,
			err,
			context.Canceled,
		)
	})

	t.Run("peer ID mismatch", func(t *testing.T) {
		t.Parallel()

		var (
			network = "dev"
			mCfg    = conn.DefaultMConnConfig()
			logger  = log.NewNoopLogger()
			keys    = []*types.NodeKey{
				types.GenerateNodeKey(),
				types.GenerateNodeKey(),
			}

			peerBehavior = &reactorPeerBehavior{
				chDescs:      make([]*conn.ChannelDescriptor, 0),
				reactorsByCh: make(map[byte]Reactor),
				handlePeerErrFn: func(_ PeerConn, err error) {
					require.NoError(t, err)
				},
				isPersistentPeerFn: func(_ types.ID) bool {
					return false
				},
				isPrivatePeerFn: func(_ types.ID) bool {
					return false
				},
			}
		)

		peers := make([]*MultiplexTransport, 0, len(keys))

		for index, key := range keys {
			addr, err := net.ResolveTCPAddr("tcp", "localhost:0")
			require.NoError(t, err)

			// Hijack the key value
			id := types.GenerateNodeKey().ID()

			na, err := types.NewNetAddress(id, addr)
			require.NoError(t, err)

			ni := types.NodeInfo{
				Network:    network, // common network
				NetAddress: na,
				Version:    "v1.0.0-rc.0",
				Moniker:    fmt.Sprintf("node-%d", index),
				VersionSet: make(versionset.VersionSet, 0), // compatible version set
				Channels:   []byte{42},                     // common channel
			}

			// Create a fresh transport
			tr := NewMultiplexTransport(ni, *key, mCfg, logger)

			// Start the transport
			require.NoError(t, tr.Listen(*na))

			t.Cleanup(func() {
				assert.NoError(t, tr.Close())
			})

			peers = append(
				peers,
				tr,
			)
		}

		// Make peer 1 --dial--> peer 2, and handshake.
		// This "upgrade" should fail because the peer shared a different
		// peer ID than what they actually used for the secret connection
		ctx, cancelFn := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelFn()

		p, err := peers[0].Dial(ctx, peers[1].netAddr, peerBehavior)
		assert.ErrorIs(t, err, errPeerIDNodeInfoMismatch)
		require.Nil(t, p)
	})

	t.Run("peer node info missing net address", func(t *testing.T) {
		t.Parallel()

		var (
			network = "dev"
			mCfg    = conn.DefaultMConnConfig()
			logger  = log.NewNoopLogger()
			keys    = []*types.NodeKey{
				types.GenerateNodeKey(),
				types.GenerateNodeKey(),
			}

			peerBehavior = &reactorPeerBehavior{
				chDescs:      make([]*conn.ChannelDescriptor, 0),
				reactorsByCh: make(map[byte]Reactor),
				handlePeerErrFn: func(_ PeerConn, err error) {
					require.NoError(t, err)
				},
				isPersistentPeerFn: func(_ types.ID) bool {
					return false
				},
				isPrivatePeerFn: func(_ types.ID) bool {
					return false
				},
			}
		)

		peers := make([]*MultiplexTransport, 0, len(keys))

		for index, key := range keys {
			addr, err := net.ResolveTCPAddr("tcp", "localhost:0")
			require.NoError(t, err)

			na, err := types.NewNetAddress(key.ID(), addr)
			require.NoError(t, err)

			ni := types.NodeInfo{
				Network:    network,
				NetAddress: na,
				Version:    "v1.0.0-rc.0",
				Moniker:    fmt.Sprintf("node-%d", index),
				VersionSet: make(versionset.VersionSet, 0),
				Channels:   []byte{42},
			}
			if index == 1 {
				ni.NetAddress = nil // malformed handshake payload
			}

			tr := NewMultiplexTransport(ni, *key, mCfg, logger)
			require.NoError(t, tr.Listen(*na))

			t.Cleanup(func() {
				assert.NoError(t, tr.Close())
			})

			peers = append(peers, tr)
		}

		ctx, cancelFn := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelFn()

		p, err := peers[0].Dial(ctx, peers[1].netAddr, peerBehavior)
		require.Error(t, err)
		assert.ErrorContains(t, err, "unable to validate node info")
		require.Nil(t, p)
	})

	t.Run("incompatible peers", func(t *testing.T) {
		t.Parallel()

		var (
			network = "dev"
			mCfg    = conn.DefaultMConnConfig()
			logger  = log.NewNoopLogger()
			keys    = []*types.NodeKey{
				types.GenerateNodeKey(),
				types.GenerateNodeKey(),
			}

			peerBehavior = &reactorPeerBehavior{
				chDescs:      make([]*conn.ChannelDescriptor, 0),
				reactorsByCh: make(map[byte]Reactor),
				handlePeerErrFn: func(_ PeerConn, err error) {
					require.NoError(t, err)
				},
				isPersistentPeerFn: func(_ types.ID) bool {
					return false
				},
				isPrivatePeerFn: func(_ types.ID) bool {
					return false
				},
			}
		)

		peers := make([]*MultiplexTransport, 0, len(keys))

		for index, key := range keys {
			addr, err := net.ResolveTCPAddr("tcp", "localhost:0")
			require.NoError(t, err)

			id := key.ID()

			na, err := types.NewNetAddress(id, addr)
			require.NoError(t, err)

			chainID := network

			if index%2 == 0 {
				chainID = "totally-random-network"
			}

			ni := types.NodeInfo{
				Network:    chainID,
				NetAddress: na,
				Version:    "v1.0.0-rc.0",
				Moniker:    fmt.Sprintf("node-%d", index),
				VersionSet: make(versionset.VersionSet, 0), // compatible version set
				Channels:   []byte{42},                     // common channel
			}

			// Create a fresh transport
			tr := NewMultiplexTransport(ni, *key, mCfg, logger)

			// Start the transport
			require.NoError(t, tr.Listen(*na))

			t.Cleanup(func() {
				assert.NoError(t, tr.Close())
			})

			peers = append(
				peers,
				tr,
			)
		}

		// Make peer 1 --dial--> peer 2, and handshake.
		// This "upgrade" should fail because the peer shared a different
		// peer ID than what they actually used for the secret connection
		ctx, cancelFn := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelFn()

		p, err := peers[0].Dial(ctx, peers[1].netAddr, peerBehavior)
		assert.ErrorIs(t, err, errIncompatibleNodeInfo)
		require.Nil(t, p)
	})

	t.Run("dialed peer ID mismatch", func(t *testing.T) {
		t.Parallel()

		var (
			network = "dev"
			mCfg    = conn.DefaultMConnConfig()
			logger  = log.NewNoopLogger()
			keys    = []*types.NodeKey{
				types.GenerateNodeKey(),
				types.GenerateNodeKey(),
			}

			peerBehavior = &reactorPeerBehavior{
				chDescs:      make([]*conn.ChannelDescriptor, 0),
				reactorsByCh: make(map[byte]Reactor),
				handlePeerErrFn: func(_ PeerConn, err error) {
					require.NoError(t, err)
				},
				isPersistentPeerFn: func(_ types.ID) bool {
					return false
				},
				isPrivatePeerFn: func(_ types.ID) bool {
					return false
				},
			}
		)

		peers := make([]*MultiplexTransport, 0, len(keys))

		for index, key := range keys {
			addr, err := net.ResolveTCPAddr("tcp", "localhost:0")
			require.NoError(t, err)

			na, err := types.NewNetAddress(key.ID(), addr)
			require.NoError(t, err)

			ni := types.NodeInfo{
				Network:    network, // common network
				NetAddress: na,
				Version:    "v1.0.0-rc.0",
				Moniker:    fmt.Sprintf("node-%d", index),
				VersionSet: make(versionset.VersionSet, 0), // compatible version set
				Channels:   []byte{42},                     // common channel
			}

			// Create a fresh transport
			tr := NewMultiplexTransport(ni, *key, mCfg, logger)

			// Start the transport
			require.NoError(t, tr.Listen(*na))

			t.Cleanup(func() {
				assert.NoError(t, tr.Close())
			})

			peers = append(
				peers,
				tr,
			)
		}

		// Make peer 1 --dial--> peer 2, and handshake
		ctx, cancelFn := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelFn()

		p, err := peers[0].Dial(
			ctx,
			types.NetAddress{
				ID:   types.GenerateNodeKey().ID(), // mismatched ID
				IP:   peers[1].netAddr.IP,
				Port: peers[1].netAddr.Port,
			},
			peerBehavior,
		)
		assert.ErrorIs(t, err, errPeerIDDialMismatch)
		assert.Nil(t, p)
	})

	t.Run("valid peer accepted", func(t *testing.T) {
		t.Parallel()

		var (
			network = "dev"
			mCfg    = conn.DefaultMConnConfig()
			logger  = log.NewNoopLogger()
			keys    = []*types.NodeKey{
				types.GenerateNodeKey(),
				types.GenerateNodeKey(),
			}

			peerBehavior = &reactorPeerBehavior{
				chDescs:      make([]*conn.ChannelDescriptor, 0),
				reactorsByCh: make(map[byte]Reactor),
				handlePeerErrFn: func(_ PeerConn, err error) {
					require.NoError(t, err)
				},
				isPersistentPeerFn: func(_ types.ID) bool {
					return false
				},
				isPrivatePeerFn: func(_ types.ID) bool {
					return false
				},
			}
		)

		peers := make([]*MultiplexTransport, 0, len(keys))

		for index, key := range keys {
			addr, err := net.ResolveTCPAddr("tcp", "localhost:0")
			require.NoError(t, err)

			na, err := types.NewNetAddress(key.ID(), addr)
			require.NoError(t, err)

			ni := types.NodeInfo{
				Network:    network, // common network
				NetAddress: na,
				Version:    "v1.0.0-rc.0",
				Moniker:    fmt.Sprintf("node-%d", index),
				VersionSet: make(versionset.VersionSet, 0), // compatible version set
				Channels:   []byte{42},                     // common channel
			}

			// Create a fresh transport
			tr := NewMultiplexTransport(ni, *key, mCfg, logger)

			// Start the transport
			require.NoError(t, tr.Listen(*na))

			t.Cleanup(func() {
				assert.NoError(t, tr.Close())
			})

			peers = append(
				peers,
				tr,
			)
		}

		// Make peer 1 --dial--> peer 2, and handshake
		ctx, cancelFn := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelFn()

		p, err := peers[0].Dial(ctx, peers[1].netAddr, peerBehavior)
		require.NoError(t, err)
		require.NotNil(t, p)

		// Make sure the new peer info is valid
		assert.Equal(t, peers[1].netAddr.ID, p.ID())

		assert.Equal(t, peers[1].nodeInfo.Channels, p.NodeInfo().Channels)
		assert.Equal(t, peers[1].nodeInfo.Moniker, p.NodeInfo().Moniker)
		assert.Equal(t, peers[1].nodeInfo.Network, p.NodeInfo().Network)
		assert.True(t, peers[1].netAddr.IP.Equal(p.RemoteIP()))

		// Attempt to dial again, expect the dial to fail
		// because the connection is already active
		dialedPeer, err := peers[0].Dial(ctx, peers[1].netAddr, peerBehavior)
		require.ErrorIs(t, err, errDuplicateConnection)
		assert.Nil(t, dialedPeer)

		// Remove the peer
		peers[0].Remove(p)
	})
}

// newNoopPeerBehavior returns a peer behavior with no reactors, which treats
// every peer as neither persistent nor private and ignores peer errors
func newNoopPeerBehavior() *reactorPeerBehavior {
	return &reactorPeerBehavior{
		reactorsByCh:       make(map[byte]Reactor),
		handlePeerErrFn:    func(PeerConn, error) {},
		isPersistentPeerFn: func(types.ID) bool { return false },
		isPrivatePeerFn:    func(types.ID) bool { return false },
	}
}

// TestMultiplexTransport_InboundHandshakeBound checks the inbound handshake
// slots: past the bound a new connection closes the oldest one still in its
// handshake, past the per-IP bound it is closed itself, and every slot frees.
func TestMultiplexTransport_InboundHandshakeBound(t *testing.T) {
	t.Parallel()

	const (
		bound      = 64 // the handshake bound each transport here is given
		boundPerIP = 4  // maxInboundHandshakesPerIP, written out so a changed constant fails
	)

	behavior := newNoopPeerBehavior()

	newTransport := func(t *testing.T, moniker string, opts ...TransportOption) *MultiplexTransport {
		t.Helper()

		withBound := func(mt *MultiplexTransport) { mt.handshakeBound = bound }

		return newLoopbackTransport(t, "dev", moniker, append(opts, withBound)...)
	}

	// dialSilent opens a connection from localIP that never sends a byte. An
	// admitted one gets the transport's handshake key and is returned open; a
	// refused one is closed with nothing written, and nil is returned.
	dialSilent := func(t *testing.T, tr *MultiplexTransport, localIP string) net.Conn {
		t.Helper()

		d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(localIP)}}
		c, err := d.Dial("tcp", tr.netAddr.DialString())
		require.NoError(t, err)

		require.NoError(t, c.SetReadDeadline(time.Now().Add(time.Second)))
		n, err := c.Read(make([]byte, 1))

		switch {
		case n > 0:
			return c
		case errors.Is(err, io.EOF):
			_ = c.Close()
			return nil
		default:
			_ = c.Close()
			require.FailNow(t, "connection neither handshaking nor closed", "err: %v", err)
			return nil
		}
	}

	// handshake completes one handshake from dialer, and has the transport's
	// Accept take it
	handshake := func(tr, dialer *MultiplexTransport) error {
		ctx, cancelFn := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancelFn()

		out, err := dialer.Dial(ctx, tr.netAddr, behavior)
		if err != nil {
			return err
		}
		dialer.Remove(out)
		defer out.CloseConn()

		in, err := tr.Accept(ctx, behavior)
		if err != nil {
			return err
		}
		tr.Remove(in)

		return in.CloseConn()
	}

	// handshakes completes n handshakes in a row with tr, more than a bound
	// holds, once the slots of the closed silent connections free
	handshakes := func(t *testing.T, tr *MultiplexTransport, n int) {
		t.Helper()

		dialer := newTransport(t, "dialer")

		// The slots of the silent connections free as their handshakes fail
		require.Eventually(t, func() bool { return handshake(tr, dialer) == nil }, 2*time.Second, 10*time.Millisecond)

		for range n {
			require.NoError(t, handshake(tr, dialer))
		}
	}

	closeAll := func(conns []net.Conn) {
		for _, c := range conns {
			_ = c.Close()
		}
	}

	// skipWithoutLoopbackIP skips where this host's loopback does not answer
	// on ip, an address other than 127.0.0.1 that a subtest dials from
	skipWithoutLoopbackIP := func(t *testing.T, ip string) {
		t.Helper()

		ln, err := net.Listen("tcp", net.JoinHostPort(ip, "0"))
		if err != nil {
			t.Skipf("loopback does not answer on %s: %v", ip, err)
		}
		_ = ln.Close()
	}

	t.Run("bound over all IPs closes the oldest", func(t *testing.T) {
		t.Parallel()

		tr := newTransport(t, "server", WithTransportAllowDuplicateIP(true))

		silent := make([]net.Conn, 0, bound+16)
		for range bound + 16 {
			c := dialSilent(t, tr, "127.0.0.1")
			require.NotNil(t, c, "a new connection was refused rather than the oldest closed")
			silent = append(silent, c)
		}

		// The first 16 are closed, an EOF or a reset; the rest stay open
		// until the read deadline
		deadline := time.Now().Add(300 * time.Millisecond)
		for i, c := range silent {
			require.NoError(t, c.SetReadDeadline(deadline))
			_, err := io.Copy(io.Discard, c)
			assert.Equal(t, i >= 16, errors.Is(err, os.ErrDeadlineExceeded), "connection %d", i)
		}
		closeAll(silent)

		handshakes(t, tr, bound)
	})

	t.Run("bound per IP", func(t *testing.T) {
		t.Parallel()
		skipWithoutLoopbackIP(t, "127.0.0.2")

		tr := newTransport(t, "server")

		var (
			silent  []net.Conn
			refused int
		)

		for range boundPerIP * 3 {
			if c := dialSilent(t, tr, "127.0.0.1"); c != nil {
				silent = append(silent, c)
			} else {
				refused++
			}
		}

		// Another IP still gets a slot
		other := dialSilent(t, tr, "127.0.0.2")
		require.NotNil(t, other)
		closeAll(append(silent, other))

		assert.Len(t, silent, boundPerIP)
		assert.Equal(t, 2*boundPerIP, refused)

		handshakes(t, tr, boundPerIP)
	})

	t.Run("silent connections from many IPs let a peer through", func(t *testing.T) {
		t.Parallel()
		for ip := range bound / boundPerIP {
			skipWithoutLoopbackIP(t, fmt.Sprintf("127.0.1.%d", ip+1))
		}

		tr := newTransport(t, "server")

		// 16 IPs hold every slot with silent connections, each dialed again
		// as soon as it is closed
		var (
			wg   sync.WaitGroup
			done = make(chan struct{})
		)
		for ip := range bound / boundPerIP {
			for range boundPerIP {
				wg.Add(1)

				go func(localIP string) {
					defer wg.Done()

					d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(localIP)}}
					for {
						select {
						case <-done:
							return
						default:
						}

						c, err := d.Dial("tcp", tr.netAddr.DialString())
						if err != nil {
							continue
						}
						_ = c.SetReadDeadline(time.Now().Add(time.Second))
						_, _ = io.Copy(io.Discard, c)
						_ = c.Close()
					}
				}(fmt.Sprintf("127.0.1.%d", ip+1))
			}
		}
		t.Cleanup(func() {
			close(done)
			wg.Wait()
		})
		time.Sleep(200 * time.Millisecond) // every slot is taken

		dialer := newTransport(t, "dialer")
		for range 10 {
			require.NoError(t, handshake(tr, dialer))
		}
	})

	t.Run("slot held until the switch takes the peer", func(t *testing.T) {
		t.Parallel()

		tr := newTransport(t, "server", WithTransportAllowDuplicateIP(true))
		dialer := newTransport(t, "dialer", WithTransportAllowDuplicateIP(true))

		// No Accept takes them: one waits in the transport's queue, and every
		// other holds its slot, which a new connection cannot take over, so
		// a dial is refused at last
		refused := false
		for range bound + 16 {
			ctx, cancelFn := context.WithTimeout(context.Background(), 2*time.Second)
			out, err := dialer.Dial(ctx, tr.netAddr, behavior)
			cancelFn()
			if err != nil {
				refused = true
				break
			}
			dialer.Remove(out)
		}
		require.True(t, refused)
		assert.Nil(t, dialSilent(t, tr, "127.0.0.1"))

		// Each peer the switch takes frees one slot
		ctx, cancelFn := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancelFn()

		_, err := tr.Accept(ctx, behavior)
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			c := dialSilent(t, tr, "127.0.0.1")
			if c != nil {
				_ = c.Close()
			}
			return c != nil
		}, time.Second, 10*time.Millisecond)
	})
}

// TestMultiplexTransport_EvictedAtHandshakeEnd checks that a connection evicted
// as its handshake ends never reaches the switch nor stays active, through the
// handshakeEnd seam, since no dial lands an eviction in that window on demand.
func TestMultiplexTransport_EvictedAtHandshakeEnd(t *testing.T) {
	t.Parallel()

	behavior := newNoopPeerBehavior()

	evicted := make(chan struct{})
	evictAtHandshakeEnd := func(mt *MultiplexTransport) {
		mt.handshakeEnd = func(s *handshakeSlots, slot *inboundSlot) {
			s.mu.Lock()
			s.evictLocked(slot)
			s.mu.Unlock()
			close(evicted)
		}
	}
	tr := newLoopbackTransport(t, "dev", "server", evictAtHandshakeEnd)
	dialer := newLoopbackTransport(t, "dev", "dialer")

	ctx, cancelFn := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelFn()

	// The dialer's side finishes, whatever the listener then does with it
	out, err := dialer.Dial(ctx, tr.netAddr, behavior)
	if err == nil {
		dialer.Remove(out)
		t.Cleanup(func() { _ = out.CloseConn() })
	}

	select {
	case <-evicted:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "the handshake never ended on the listening side")
	}

	// No peer reaches the switch
	acceptCtx, acceptCancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer acceptCancel()

	_, err = tr.Accept(acceptCtx, behavior)
	assert.ErrorIs(t, err, context.DeadlineExceeded)

	// And no active connection is left behind
	active := 0
	tr.activeConns.Range(func(any, any) bool {
		active++
		return true
	})
	assert.Zero(t, active)
}

func TestInboundHandshakeBound(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		limit uint64
		ok    bool
		want  int
	}{
		{4096, true, 1024},         // a quarter of the soft limit
		{2000, true, 500},          // likewise
		{100, true, 64},            // floor
		{1 << 20, true, 1024},      // ceiling
		{0, false, 64},             // unreadable
		{math.MaxUint64, true, 64}, // no limit, as Linux reports it
		{math.MaxInt64, true, 64},  // no limit, as the BSDs report it
	} {
		assert.Equal(t, tc.want, inboundHandshakeBound(tc.limit, tc.ok), "limit %d, readable %v", tc.limit, tc.ok)
	}
}

// fakeConn is a connection from a remote IP that records its closing
type fakeConn struct {
	net.Conn
	ip     string
	closed bool
}

func (c *fakeConn) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.ParseIP(c.ip), Port: 1} }
func (c *fakeConn) Close() error         { c.closed = true; return nil }

func TestHandshakeSlotsPerSource(t *testing.T) {
	t.Parallel()

	s := handshakeSlots{max: 64, perIP: make(map[string]int), maxPerIP: maxInboundHandshakesPerIP}
	acquire := func(ip string) *inboundSlot { return s.acquire(&fakeConn{ip: ip}) }

	// Distinct addresses of one IPv6 /64 share its bound; another /64 does not
	for i := range maxInboundHandshakesPerIP {
		require.NotNil(t, acquire(fmt.Sprintf("2001:db8::%x", i+1)))
	}
	assert.Nil(t, acquire("2001:db8::ff"))
	assert.Nil(t, acquire("2001:db8::1:0:0:1")) // the same /64, other bits past 64
	assert.NotNil(t, acquire("2001:db8:0:1::1"))

	// An IPv4-mapped address is its IPv4 address
	for range maxInboundHandshakesPerIP {
		require.NotNil(t, acquire("192.0.2.1"))
	}
	assert.Nil(t, acquire("::ffff:192.0.2.1"))
	assert.NotNil(t, acquire("192.0.2.2"))

	// A translator in front of an IPv6-only node shows each IPv4 client as
	// 64:ff9b::<its IPv4 address>, so the source is that IPv4 address
	for range maxInboundHandshakesPerIP {
		require.NotNil(t, acquire("192.0.2.3"))
	}
	assert.Nil(t, acquire("64:ff9b::c000:203"))
	assert.NotNil(t, acquire("64:ff9b::c000:204"))

	// Outside 64:ff9b::/96 the address is an ordinary IPv6 one
	for i := range maxInboundHandshakesPerIP {
		require.NotNil(t, acquire(fmt.Sprintf("64:ff9b::1:c000:%x", i+0x205)))
	}
	assert.Nil(t, acquire("64:ff9b::1:c633:6401"))
}

func TestHandshakeSlots(t *testing.T) {
	t.Parallel()

	const bound = 64

	s := handshakeSlots{max: bound, perIP: make(map[string]int), maxPerIP: maxInboundHandshakesPerIP}

	var (
		conns []*fakeConn
		held  []*inboundSlot
	)
	acquire := func(ip string) *inboundSlot {
		c := &fakeConn{ip: ip}
		slot := s.acquire(c)
		if slot != nil {
			conns = append(conns, c)
			held = append(held, slot)
		}
		return slot
	}

	// Fill every slot from 16 IPs; a fifth from one IP is refused
	for i := range bound {
		require.NotNil(t, acquire(fmt.Sprintf("10.0.0.%d", i/maxInboundHandshakesPerIP)))
	}
	assert.Nil(t, acquire("10.0.0.0"))

	// The first slot's handshake is over, so a new IP closes the second
	require.True(t, s.handshakeDone(held[0]))
	require.NotNil(t, acquire("10.0.1.0"))
	assert.False(t, conns[0].closed)
	assert.True(t, conns[1].closed)
	assert.False(t, s.handshakeDone(held[1]), "an evicted slot still reads as held")
	assert.Equal(t, bound, s.total)
	assert.Equal(t, maxInboundHandshakesPerIP-1, s.perIP["10.0.0.0"])

	// Releasing every slot, the evicted one included, frees each once
	for _, slot := range held {
		s.release(slot)
	}
	assert.Zero(t, s.total)
	assert.Empty(t, s.perIP)
	assert.Zero(t, s.pending.Len())
}

// TestMaxInboundHandshakesPerIPUnderClusterDials checks the per-source bound
// stays under the 5 loopback dials of TestMakeConnectedPeersAllowsOneIP in
// tm2/pkg/internal/p2p, which only pins the cluster's lift while it does.
func TestMaxInboundHandshakesPerIPUnderClusterDials(t *testing.T) {
	t.Parallel()

	assert.Less(t, maxInboundHandshakesPerIP, 5)
}

func TestMultiplexTransport_AcceptBackoff(t *testing.T) {
	t.Parallel()

	// errNoDescriptor is what Accept returns once the process has no descriptor left
	errNoDescriptor := errors.New("too many open files")

	// runLoop runs the accept loop until the test ends, over a listener whose
	// Accept returns acceptFn(n) on its nth call, and returns the times of the
	// first count calls
	runLoop := func(t *testing.T, count int, acceptFn func(n int) (net.Conn, error)) []time.Time {
		t.Helper()

		var (
			mu    sync.Mutex
			calls []time.Time
			done  = make(chan struct{})
		)

		transport := NewMultiplexTransport(
			types.NodeInfo{},
			*types.GenerateNodeKey(),
			conn.DefaultMConnConfig(),
			log.NewNoopLogger(),
		)
		transport.listener = &mockListener{
			acceptFn: func() (net.Conn, error) {
				mu.Lock()
				defer mu.Unlock()

				calls = append(calls, time.Now())
				if len(calls) == count {
					close(done)
				}

				return acceptFn(len(calls))
			},
		}

		go transport.runAcceptLoop(transport.ctx)

		t.Cleanup(func() {
			require.NoError(t, transport.Close())

			// Accept keeps failing after Close, so the loop can only leave
			// through the context Close cancels
			select {
			case _, ok := <-transport.peerCh:
				assert.False(t, ok)
			case <-time.After(2 * time.Second):
				t.Error("accept loop did not stop")
			}
		})

		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("accept was not retried")
		}

		mu.Lock()
		defer mu.Unlock()

		return slices.Clone(calls[:count])
	}

	t.Run("failing accept waits between attempts", func(t *testing.T) {
		t.Parallel()

		calls := runLoop(t, 11, func(int) (net.Conn, error) {
			return nil, errNoDescriptor
		})

		// The wait doubles from 5ms and stops at 1s
		waits := []time.Duration{5, 10, 20, 40, 80, 160, 320, 640, 1000, 1000}
		for i, wait := range waits {
			assert.GreaterOrEqual(t, calls[i+1].Sub(calls[i]), wait*time.Millisecond, "wait %d", i)
		}
		assert.Less(t, calls[10].Sub(calls[9]), 1500*time.Millisecond)
		assert.Less(t, calls[10].Sub(calls[0]), 3800*time.Millisecond)
	})

	t.Run("accepted connection resets the wait", func(t *testing.T) {
		t.Parallel()

		// Six failures, one connection, then failures again
		calls := runLoop(t, 9, func(n int) (net.Conn, error) {
			if n == 7 {
				local, remote := net.Pipe()
				_ = remote.Close()

				return local, nil
			}

			return nil, errNoDescriptor
		})

		// Six failures grow the wait to 160ms. The connection does not wait
		// that long, and the next failure waits 5ms again rather than 320ms.
		assert.Less(t, calls[7].Sub(calls[6]), 160*time.Millisecond)
		assert.Less(t, calls[8].Sub(calls[7]), 50*time.Millisecond)
	})
}
