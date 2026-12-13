package upstream

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scriptedListener is a net.Listener whose Accept calls the function.
type scriptedListener func() (net.Conn, error)

func (l scriptedListener) Accept() (net.Conn, error) { return l() }
func (l scriptedListener) Close() error              { return nil }
func (l scriptedListener) Addr() net.Addr            { return &net.TCPAddr{} }

func TestSignerListenerEndpoint_AcceptBackoff(t *testing.T) {
	t.Parallel()

	// errNoDescriptor is what Accept returns once the process has no descriptor left
	errNoDescriptor := errors.New("accept tcp: too many open files")

	// runLoop starts an endpoint over a listener whose Accept returns
	// acceptFn(n) on its nth call, takes each connection the endpoint hands off
	// and asks for the next, and returns the times of the first count calls
	runLoop := func(t *testing.T, count int, acceptFn func(n int) (net.Conn, error)) []time.Time {
		t.Helper()

		var (
			mu    sync.Mutex
			calls []time.Time
			done  = make(chan struct{})
		)

		ep := NewSignerListenerEndpoint(log.NewNoopLogger(), scriptedListener(func() (net.Conn, error) {
			mu.Lock()
			defer mu.Unlock()

			calls = append(calls, time.Now())
			if len(calls) == count {
				close(done)
			}

			return acceptFn(len(calls))
		}), SignerListenerEndpointTimeoutReadWrite(time.Minute)) // no ping within the test
		require.NoError(t, ep.Start())
		t.Cleanup(func() { require.NoError(t, ep.Stop()) })

		go func() {
			for {
				select {
				case c := <-ep.connectionAvailableCh:
					_ = c.Close()
					ep.triggerConnect()
				case <-ep.Quit():
					return
				}
			}
		}()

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

	for name, err := range map[string]error{
		"rejected connection": fmt.Errorf("%w: SecretConnection handshake: %w", errConnRejected, io.EOF),
		"expired deadline":    &net.OpError{Op: "accept", Net: "tcp", Err: os.ErrDeadlineExceeded},
	} {
		t.Run(name+" restarts the wait", func(t *testing.T) {
			t.Parallel()

			// Six failures, then err, then failures again
			calls := runLoop(t, 9, func(n int) (net.Conn, error) {
				if n == 7 {
					return nil, err
				}

				return nil, errNoDescriptor
			})

			assert.Less(t, calls[8].Sub(calls[7]), 50*time.Millisecond)
		})
	}

	t.Run("stop during a wait ends the loop", func(t *testing.T) {
		t.Parallel()

		eighth := make(chan struct{})
		var calls atomic.Int64

		ep := NewSignerListenerEndpoint(log.NewNoopLogger(), scriptedListener(func() (net.Conn, error) {
			if calls.Add(1) == 8 {
				close(eighth)
			}

			return nil, errNoDescriptor
		}), SignerListenerEndpointTimeoutReadWrite(time.Minute))
		require.NoError(t, ep.Start())

		select {
		case <-eighth:
		case <-time.After(5 * time.Second):
			t.Fatal("accept was not retried")
		}

		// The eighth failure starts a 640ms wait, which Stop ends
		require.NoError(t, ep.Stop())

		loop := fmt.Sprintf("serviceLoop(%p", ep)
		assert.Eventually(t, func() bool {
			buf := make([]byte, 1<<20)
			return !strings.Contains(string(buf[:runtime.Stack(buf, true)]), loop)
		}, 300*time.Millisecond, 5*time.Millisecond)
	})

	t.Run("rejected connection and expired deadline do not wait", func(t *testing.T) {
		t.Parallel()

		rejected := fmt.Errorf("%w: SecretConnection handshake: %w", errConnRejected, io.EOF)
		expired := &net.OpError{Op: "accept", Net: "tcp", Err: os.ErrDeadlineExceeded}

		calls := runLoop(t, 12, func(n int) (net.Conn, error) {
			if n%2 == 0 {
				return nil, rejected
			}

			return nil, expired
		})

		// Six waits of either kind would take 315ms
		assert.Less(t, calls[11].Sub(calls[0]), 150*time.Millisecond)
	})
}

// TestTCPListener_AcceptErrorKinds pins the errors the endpoint's wait tells
// apart: a connection refused after it was accepted, and an expired deadline.
func TestTCPListener_AcceptErrorKinds(t *testing.T) {
	// The runtime closes an unreachable connection on its own, so the
	// client's EOF would not show that Accept closed the one it refused.
	// SetGCPercent is process-wide, hence no t.Parallel.
	defer debug.SetGCPercent(debug.SetGCPercent(-1))

	raw, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	other := ed25519.GenPrivKey().PubKey().(ed25519.PubKeyEd25519)
	ln := NewTCPListener(raw.(*net.TCPListener), ed25519.GenPrivKey(), []ed25519.PubKeyEd25519{other},
		TCPListenerTimeoutAccept(100*time.Millisecond))
	t.Cleanup(func() { _ = ln.Close() })

	// No client: the accept deadline expires
	_, err = ln.Accept()
	assert.ErrorIs(t, err, os.ErrDeadlineExceeded)
	assert.NotErrorIs(t, err, errConnRejected)

	// A client closing before the handshake
	go func() {
		c, err := net.Dial("tcp", raw.Addr().String())
		if err == nil {
			_ = c.Close()
		}
	}()
	_, err = ln.Accept()
	assert.ErrorIs(t, err, errConnRejected)

	// A client completing the handshake with a key outside the allowlist, whose
	// read ends only when the listener closes the connection it refused
	clientRead := make(chan error, 1)
	go func() {
		c, err := net.Dial("tcp", raw.Addr().String())
		if err != nil {
			clientRead <- err
			return
		}
		defer c.Close()

		_, _ = MakeSecretConnection(c, ed25519.GenPrivKey())
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, err = c.Read(make([]byte, 1))
		clientRead <- err
	}()
	_, err = ln.Accept()
	assert.ErrorIs(t, err, errConnRejected)
	assert.ErrorContains(t, err, "not in allowlist")
	assert.ErrorIs(t, <-clientRead, io.EOF)
}
