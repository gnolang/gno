package p2p

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/p2p/config"
	"github.com/gnolang/gno/tm2/pkg/p2p/conn"
	"github.com/gnolang/gno/tm2/pkg/p2p/mock"
	"github.com/gnolang/gno/tm2/pkg/p2p/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// linesAtOrAbove returns the lines of a text handler's output at the given
// level or above that contain match
func linesAtOrAbove(out string, level slog.Level, match string) []string {
	var lines []string

	for line := range strings.SplitSeq(out, "\n") {
		if !strings.Contains(line, match) {
			continue
		}

		for _, l := range []slog.Level{slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError} {
			if l >= level && strings.Contains(line, "level="+l.String()+" ") {
				lines = append(lines, line)
			}
		}
	}

	return lines
}

// connectAndDrop connects a peer to a running switch, has the peer end the
// connection with drop, and returns what the switch logged at debug level, and
// the peer's ID
func connectAndDrop(t *testing.T, drop func(raw net.Conn, p PeerConn)) (string, types.ID) {
	t.Helper()

	serverTr := newLoopbackTransport(t, "dev", "server")

	sw := NewMultiplexSwitch(serverTr)
	logs := &lockedBuffer{}
	sw.SetLogger(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	require.NoError(t, sw.Start())
	t.Cleanup(func() { _ = sw.Stop() })

	// The dialer's raw socket, to end the connection the way a remote host does
	var raw net.Conn

	clientTr := newLoopbackTransport(t, "dev", "client")
	clientTr.connUpgradeFn = func(c io.ReadWriteCloser, key ed25519.PrivKeyEd25519) (*conn.SecretConnection, error) {
		raw = c.(net.Conn)

		return conn.MakeSecretConnection(c, key)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)

	p, err := clientTr.Dial(ctx, serverTr.netAddr, &reactorPeerBehavior{
		chDescs:            make([]*conn.ChannelDescriptor, 0),
		reactorsByCh:       make(map[byte]Reactor),
		handlePeerErrFn:    func(PeerConn, error) {},
		isPersistentPeerFn: func(types.ID) bool { return false },
		isPrivatePeerFn:    func(types.ID) bool { return false },
	})
	require.NoError(t, err)
	require.NoError(t, p.Start())
	t.Cleanup(func() { _ = p.Stop() })

	id := clientTr.netAddr.ID

	require.Eventually(t, func() bool {
		return sw.Peers().Has(id)
	}, 10*time.Second, 10*time.Millisecond)

	drop(raw, p)

	require.Eventually(t, func() bool {
		return strings.Contains(logs.String(), "Removed peer")
	}, 10*time.Second, 10*time.Millisecond)

	// The peer is removed last, after its connection and the peer itself
	// stopped, so its whole teardown is logged by now
	return logs.String(), id
}

// withoutLifecycle drops the Starting/Stopping lines BaseService logs for the
// peer and its connection, which this change leaves as they are
func withoutLifecycle(lines []string) []string {
	var kept []string

	for _, line := range lines {
		if strings.Contains(line, `msg="Starting `) || strings.Contains(line, `msg="Stopping `) {
			continue
		}

		kept = append(kept, line)
	}

	return kept
}

// TestMultiplexSwitch_PeerDisconnectLogsOneInfoLineEach has a peer close or
// reset its connection, which peers do all the time, and checks the switch
// logs the peer's arrival and removal on one Info line each, and nothing at
// Warn or above
func TestMultiplexSwitch_PeerDisconnectLogsOneInfoLineEach(t *testing.T) {
	t.Parallel()

	testTable := []struct {
		name   string
		drop   func(raw net.Conn, p PeerConn)
		reason string
	}{
		{
			"closed",
			func(_ net.Conn, p PeerConn) { _ = p.Stop() },
			"reason=EOF",
		},
		{
			"reset",
			func(raw net.Conn, _ PeerConn) {
				// Discarding unsent data on close sends a TCP RST
				_ = raw.(*net.TCPConn).SetLinger(0)
				_ = raw.Close()
			},
			"connection reset by peer",
		},
	}

	for _, testCase := range testTable {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			out, id := connectAndDrop(t, testCase.drop)

			assert.Empty(t, linesAtOrAbove(out, slog.LevelWarn, string(id)))

			info := withoutLifecycle(linesAtOrAbove(out, slog.LevelInfo, string(id)))
			require.Len(t, info, 2, "%s", strings.Join(info, "\n"))
			assert.Contains(t, info[0], "Added peer")
			assert.Contains(t, info[1], "Removed peer")
			assert.Contains(t, info[1], testCase.reason)
		})
	}
}

func TestMultiplexSwitch_StopPeerForErrorLogLevel(t *testing.T) {
	t.Parallel()

	testTable := []struct {
		name  string
		err   error
		level slog.Level
	}{
		{"closed by the peer", io.EOF, slog.LevelDebug},
		{"reset by the peer", &net.OpError{Op: "read", Err: os.NewSyscallError("read", syscall.ECONNRESET)}, slog.LevelDebug},
		{"unresponsive peer", errors.New("pong timeout"), slog.LevelError},
		{"protocol violation", errors.New("unknown channel 7F"), slog.LevelError},
	}

	for _, testCase := range testTable {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var (
				sw = NewMultiplexSwitch(&mockTransport{removeFn: func(PeerConn) {}})
				p  = mock.GeneratePeers(t, 1)[0]
			)

			logs := &lockedBuffer{}
			sw.SetLogger(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))

			withRealStop(p)
			require.NoError(t, sw.addPeer(p))

			sw.StopPeerForError(p, testCase.err)

			stopping := linesAtOrAbove(logs.String(), slog.LevelDebug, "Stopping peer for error")
			require.Len(t, stopping, 1)
			assert.Contains(t, stopping[0], "level="+testCase.level.String()+" ")
			assert.Len(t, linesAtOrAbove(logs.String(), slog.LevelInfo, "Removed peer"), 1)
		})
	}
}

// TestMultiplexSwitch_StopLogsRemovedPeerWithoutReason stops a switch with a
// peer and checks the peer's removal is logged once, without a reason, since
// the switch stopping gives none
func TestMultiplexSwitch_StopLogsRemovedPeerWithoutReason(t *testing.T) {
	t.Parallel()

	var (
		sw = NewMultiplexSwitch(&mockTransport{removeFn: func(PeerConn) {}})
		p  = mock.GeneratePeers(t, 1)[0]
	)

	logs := &lockedBuffer{}
	sw.SetLogger(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))

	withRealStop(p)
	require.NoError(t, sw.addPeer(p))

	sw.OnStop()

	removed := linesAtOrAbove(logs.String(), slog.LevelInfo, "Removed peer")
	require.Len(t, removed, 1)
	assert.NotContains(t, removed[0], "reason=")
}

// peerOnStoppedConn returns a running peer with the channel whose connection
// stopped, as a connection that fails does before it reports the error that
// stops the peer
func peerOnStoppedConn(t *testing.T, chID byte) PeerConn {
	t.Helper()

	local, remote := net.Pipe()
	t.Cleanup(func() { _ = remote.Close() })

	key := types.GenerateNodeKey()

	tcpAddr, err := net.ResolveTCPAddr("tcp", "127.0.0.1:26656")
	require.NoError(t, err)

	netAddr, err := types.NewNetAddress(key.ID(), tcpAddr)
	require.NoError(t, err)

	p := newPeer(
		&ConnInfo{Conn: local, RemoteIP: tcpAddr.IP, SocketAddr: netAddr},
		types.NodeInfo{NetAddress: netAddr, Channels: []byte{chID}},
		&ConnConfig{
			MConfig:      conn.MConfigFromP2P(config.DefaultP2PConfig()),
			ReactorsByCh: make(map[byte]Reactor),
			ChDescs:      []*conn.ChannelDescriptor{{ID: chID, Priority: 1}},
			OnPeerError:  func(PeerConn, error) {},
		},
	)
	require.NoError(t, p.Start())
	t.Cleanup(func() { _ = p.Stop() })

	require.NoError(t, p.(*peer).mConn.Stop())
	require.True(t, p.IsRunning())

	return p
}

// TestMultiplexSwitch_BroadcastFailureLogLevel broadcasts to peers that refuse
// the send, and checks a peer stopping or lacking the channel is logged at
// Debug, and a running peer with the channel, whose queue stayed full, at Warn
func TestMultiplexSwitch_BroadcastFailureLogLevel(t *testing.T) {
	t.Parallel()

	const chID = byte(0x01)

	// mockPeer returns a peer that refuses every send
	mockPeer := func(t *testing.T, running bool, channels []byte) PeerConn {
		t.Helper()

		p := mock.GeneratePeers(t, 1)[0]
		p.NodeInfoFn = func() types.NodeInfo {
			return types.NodeInfo{Channels: channels}
		}
		p.SendFn = func(byte, []byte) bool { return false }

		if running {
			require.NoError(t, p.Start())
		}

		return p
	}

	testTable := []struct {
		name        string
		running     bool
		channels    []byte
		connStopped bool
		level       slog.Level
	}{
		{"stopped peer", false, []byte{chID}, false, slog.LevelDebug},
		{"peer without the channel", true, []byte{0x02}, false, slog.LevelDebug},
		{"peer whose connection stopped", true, []byte{chID}, true, slog.LevelDebug},
		{"running peer with a full queue", true, []byte{chID}, false, slog.LevelWarn},
	}

	for _, testCase := range testTable {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			const numPeers = 10

			sw := NewMultiplexSwitch(nil)

			logs := &lockedBuffer{}
			sw.SetLogger(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))

			sw.peers = newSet()

			for range numPeers {
				var p PeerConn
				if testCase.connStopped {
					p = peerOnStoppedConn(t, chID)
				} else {
					p = mockPeer(t, testCase.running, testCase.channels)
				}

				require.NoError(t, sw.peers.Add(p))
			}

			sw.Broadcast(chID, []byte("data"))

			require.Eventually(t, func() bool {
				return len(linesAtOrAbove(logs.String(), slog.LevelDebug, "unable to perform broadcast")) == numPeers
			}, 5*time.Second, time.Millisecond)

			for _, line := range linesAtOrAbove(logs.String(), slog.LevelDebug, "") {
				assert.Contains(t, line, "level="+testCase.level.String()+" ")
			}
		})
	}
}
