package upstream

import (
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestTimeoutConn_ReadDeadline checks that each read gets its own per-read
// deadline, and that a deadline the caller sets caps it without extending it.
func TestTimeoutConn_ReadDeadline(t *testing.T) {
	t.Parallel()

	const timeout = 200 * time.Millisecond

	// pipe returns a timeoutConn over one end of a pipe, with a per-read
	// deadline of perRead, and the other end.
	pipe := func(t *testing.T, perRead time.Duration) (*timeoutConn, net.Conn) {
		t.Helper()
		conn, peer := net.Pipe()
		t.Cleanup(func() { _ = conn.Close(); _ = peer.Close() })
		return newTimeoutConn(conn, perRead), peer
	}

	// readExpires checks that a read on c, with nothing sent, fails on its
	// deadline less than two deadlines from now.
	readExpires := func(t *testing.T, c *timeoutConn) {
		t.Helper()
		start := time.Now()
		done := make(chan error, 1)
		go func() {
			_, err := c.Read(make([]byte, 1))
			done <- err
		}()
		select {
		case err := <-done:
			require.ErrorIs(t, err, os.ErrDeadlineExceeded)
			require.Less(t, time.Since(start), 2*timeout)
		case <-time.After(10 * timeout):
			t.Fatal("read still blocked after ten deadlines")
		}
	}

	t.Run("reads with no deadline set each get the per-read deadline", func(t *testing.T) {
		t.Parallel()

		c, peer := pipe(t, timeout)
		go func() { _, _ = peer.Write([]byte{1, 2}) }()

		// A deadline left over from the first read would fail the second,
		// although its byte is already waiting
		buf := make([]byte, 1)
		_, err := c.Read(buf)
		require.NoError(t, err)
		time.Sleep(timeout + timeout/2)
		_, err = c.Read(buf)
		require.NoError(t, err)

		readExpires(t, c)
	})

	t.Run("a deadline set with no per-read deadline reaches the connection", func(t *testing.T) {
		t.Parallel()

		for _, set := range []func(*timeoutConn, time.Time) error{(*timeoutConn).SetReadDeadline, (*timeoutConn).SetDeadline} {
			c, _ := pipe(t, 0)
			require.NoError(t, set(c, time.Now().Add(timeout)))
			readExpires(t, c)
		}
	})

	t.Run("a ceiling later than the per-read deadline leaves it in force", func(t *testing.T) {
		t.Parallel()

		c, _ := pipe(t, timeout)
		require.NoError(t, c.SetReadDeadline(time.Now().Add(4*timeout)))
		readExpires(t, c)
	})

	t.Run("SetDeadline replaces the read ceiling", func(t *testing.T) {
		t.Parallel()

		// The per-read deadline is four deadlines, so only the ceiling ends
		// the last read within two
		c, peer := pipe(t, 4*timeout)
		require.NoError(t, c.SetReadDeadline(time.Now())) // a ceiling already past
		require.NoError(t, c.SetDeadline(time.Now().Add(timeout)))

		// The past ceiling no longer fails a read whose byte arrives
		go func() { _, _ = peer.Write([]byte{1}) }()
		_, err := c.Read(make([]byte, 1))
		require.NoError(t, err)

		readExpires(t, c)
	})
}

// gatedConn holds its first SetReadDeadline, the one a read arms, until
// released is closed, and passes every later call straight through.
type gatedConn struct {
	net.Conn
	calls    atomic.Int32
	entered  chan struct{}
	released chan struct{}
}

func (c *gatedConn) SetReadDeadline(t time.Time) error {
	if c.calls.Add(1) == 1 {
		close(c.entered)
		<-c.released
	}
	return c.Conn.SetReadDeadline(t)
}

// TestTimeoutConn_CeilingSetWhileReadArms checks that a ceiling set while a
// read arms its per-read deadline ends that read instead of being overwritten.
func TestTimeoutConn_CeilingSetWhileReadArms(t *testing.T) {
	t.Parallel()

	const timeout = 5 * time.Second
	setters := map[string]func(*timeoutConn, time.Time) error{
		"SetReadDeadline": (*timeoutConn).SetReadDeadline,
		"SetDeadline":     (*timeoutConn).SetDeadline,
	}
	for name, set := range setters {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			conn, peer := net.Pipe()
			t.Cleanup(func() { _ = conn.Close(); _ = peer.Close() })
			gated := &gatedConn{Conn: conn, entered: make(chan struct{}), released: make(chan struct{})}
			c := newTimeoutConn(gated, timeout)

			readErr := make(chan error, 1)
			go func() {
				_, err := c.Read(make([]byte, 1))
				readErr <- err
			}()
			<-gated.entered

			// A ceiling already past, set while the read is held arming its
			// deadline
			setErr := make(chan error, 1)
			go func() { setErr <- set(c, time.Now()) }()
			// Time for the setter to reach the lock, or the socket where no
			// lock holds it
			time.Sleep(50 * time.Millisecond)
			close(gated.released)
			require.NoError(t, <-setErr)

			select {
			case err := <-readErr:
				require.ErrorIs(t, err, os.ErrDeadlineExceeded)
			case <-time.After(timeout / 5):
				t.Fatal("read outlived a ceiling already past")
			}
		})
	}
}
