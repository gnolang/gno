package upstream

import (
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTCPListener_HandshakeDeadline checks that one deadline bounds the whole
// handshake, and that an authenticated connection keeps the per-read deadline.
func TestTCPListener_HandshakeDeadline(t *testing.T) {
	t.Parallel()

	const readWriteTimeout = 200 * time.Millisecond

	newListener := func(t *testing.T, signerKey ed25519.PrivKeyEd25519, readWrite time.Duration) (*TCPListener, string) {
		t.Helper()

		raw, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)

		ln := NewTCPListener(raw.(*net.TCPListener), ed25519.GenPrivKey(),
			[]ed25519.PubKeyEd25519{signerKey.PubKey().(ed25519.PubKeyEd25519)},
			TCPListenerTimeoutReadWrite(readWrite))
		t.Cleanup(func() { _ = ln.Close() })

		return ln, raw.Addr().String()
	}

	// dialSigner dials addr as signerKey, then handshakes and writes msg, if
	// any, in the background. The connection stays open until the test ends.
	dialSigner := func(t *testing.T, addr string, signerKey ed25519.PrivKeyEd25519, msg []byte) <-chan error {
		t.Helper()

		c, err := net.Dial("tcp", addr)
		require.NoError(t, err)
		t.Cleanup(func() { _ = c.Close() })

		sent := make(chan error, 1)
		go func() {
			sc, err := MakeSecretConnection(c, signerKey)
			if err == nil && msg != nil {
				_, err = sc.Write(msg)
			}
			sent <- err
		}()
		return sent
	}

	t.Run("trickled handshake fails within one deadline", func(t *testing.T) {
		t.Parallel()

		ln, addr := newListener(t, ed25519.GenPrivKey(), readWriteTimeout)
		slow, err := net.Dial("tcp", addr)
		require.NoError(t, err)
		t.Cleanup(func() { _ = slow.Close() })

		// The listener closes the connection when the handshake fails, so this
		// read ends on EOF or a reset, never on its own deadline
		slowClosed := make(chan error, 1)
		go func() {
			_ = slow.SetReadDeadline(time.Now().Add(4 * readWriteTimeout))
			_, err := io.Copy(io.Discard, slow)
			slowClosed <- err
		}()

		// Announce a 1000-byte handshake message, varint e8 07, then send one
		// byte of it every half deadline, each inside the per-read deadline
		go func() {
			if _, err := slow.Write([]byte{0xe8, 0x07}); err != nil {
				return
			}
			for range 30 {
				time.Sleep(readWriteTimeout / 2)
				if _, err := slow.Write([]byte{0}); err != nil {
					return
				}
			}
		}()

		// A deadline twice as long would end Accept past this bound
		start := time.Now()
		_, err = ln.Accept()
		require.Error(t, err)
		assert.Less(t, time.Since(start), readWriteTimeout+readWriteTimeout/2)

		assert.NotErrorIs(t, <-slowClosed, os.ErrDeadlineExceeded)
	})

	t.Run("authenticated connection keeps the per-read deadline", func(t *testing.T) {
		t.Parallel()

		signerKey := ed25519.GenPrivKey()
		ln, addr := newListener(t, signerKey, readWriteTimeout)
		sent := dialSigner(t, addr, signerKey, []byte("ping"))

		conn, err := ln.Accept()
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close() })

		// Read after the handshake deadline: had Accept left it in place,
		// this read would fail although the message has already arrived.
		time.Sleep(readWriteTimeout + readWriteTimeout/2)
		buf := make([]byte, 4)
		_, err = io.ReadFull(conn, buf)
		require.NoError(t, err)
		assert.Equal(t, "ping", string(buf))
		require.NoError(t, <-sent)

		// With nothing sent, the read still expires after one deadline.
		start := time.Now()
		_, err = conn.Read(buf)
		assert.ErrorIs(t, err, os.ErrDeadlineExceeded)
		assert.Less(t, time.Since(start), 2*readWriteTimeout)
	})

	t.Run("zero read-write timeout lets the handshake complete", func(t *testing.T) {
		t.Parallel()

		signerKey := ed25519.GenPrivKey()
		ln, addr := newListener(t, signerKey, 0)
		dialSigner(t, addr, signerKey, nil)

		conn, err := ln.Accept()
		require.NoError(t, err)
		_ = conn.Close()
	})
}
