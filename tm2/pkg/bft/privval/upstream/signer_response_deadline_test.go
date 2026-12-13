package upstream_test

import (
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gnolang/gno/tm2/pkg/bft/privval/upstream"
	"github.com/gnolang/gno/tm2/pkg/bft/privval/upstream/upstreampb"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// slowWriteConn writes at full speed until slow is set. From then on each
// write waits delay, then sends its bytes one at a time, gap apart.
type slowWriteConn struct {
	net.Conn
	gap   time.Duration
	delay time.Duration
	slow  atomic.Bool
}

func (c *slowWriteConn) Write(b []byte) (int, error) {
	if !c.slow.Load() {
		return c.Conn.Write(b)
	}
	time.Sleep(c.delay)
	for i := range b {
		time.Sleep(c.gap)
		if _, err := c.Conn.Write(b[i : i+1]); err != nil {
			return i, err
		}
	}
	return len(b), nil
}

// TestSignerClient_SignResponseDeadline checks that one read deadline bounds
// a whole sign response over the tmkms TCP listener, however slowly it is sent.
func TestSignerClient_SignResponseDeadline(t *testing.T) {
	t.Parallel()

	const timeout = 200 * time.Millisecond
	signature := []byte{0xde, 0xad, 0xbe, 0xef}

	// within runs f, fails the test once f outlives ten read deadlines, and
	// returns how long f took and its error.
	within := func(t *testing.T, f func() error) (time.Duration, error) {
		t.Helper()
		start := time.Now()
		done := make(chan error, 1)
		go func() { done <- f() }()
		var err error
		select {
		case err = <-done:
		case <-time.After(10 * timeout):
			t.Fatal("still waiting after ten read deadlines")
		}
		return time.Since(start), err
	}

	// signVote times one SignVote against a signer that answers at full speed
	// until its sign response, which it writes through signerConn set slow.
	signVote := func(t *testing.T, signerConn *slowWriteConn) (time.Duration, error) {
		t.Helper()

		raw, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		require.NoError(t, err)
		signerKey := ed25519.GenPrivKey()
		validatorPubKey, err := upstream.PubKeyToProto(ed25519.GenPrivKey().PubKey())
		require.NoError(t, err)
		ln := upstream.NewTCPListener(raw, ed25519.GenPrivKey(),
			[]ed25519.PubKeyEd25519{signerKey.PubKey().(ed25519.PubKeyEd25519)},
			upstream.TCPListenerTimeoutReadWrite(timeout))
		endpoint := upstream.NewSignerListenerEndpoint(log.NewNoopLogger(), ln, upstream.SignerListenerEndpointTimeoutReadWrite(timeout))
		client, err := upstream.NewSignerClient(endpoint, "test-chain")
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Close() })

		conn, err := net.Dial("tcp", raw.Addr().String())
		require.NoError(t, err)
		// Runs before client.Close, ending a client read blocked on the
		// signer that would otherwise hold Close.
		t.Cleanup(func() { _ = conn.Close() })
		signerConn.Conn = conn

		go func() {
			sconn, err := upstream.MakeSecretConnection(signerConn, signerKey)
			if err != nil {
				return
			}
			r := upstream.NewDelimitedReader(sconn, upstream.MaxRemoteSignerMsgSize)
			w := upstream.NewDelimitedWriter(sconn)
			for {
				var req upstreampb.Message
				if _, err := r.ReadMsg(&req); err != nil {
					return
				}
				inner, err := upstream.UnwrapMsg(&req)
				if err != nil {
					return
				}
				var resp any
				switch m := inner.(type) {
				case *upstreampb.PingRequest:
					resp = &upstreampb.PingResponse{}
				case *upstreampb.PubKeyRequest:
					resp = &upstreampb.PubKeyResponse{PubKey: validatorPubKey}
				case *upstreampb.SignVoteRequest:
					m.Vote.Signature = signature
					resp = &upstreampb.SignedVoteResponse{Vote: m.Vote}
					signerConn.slow.Store(true)
				default:
					return
				}
				if _, err := w.WriteMsg(upstream.WrapMsg(resp)); err != nil {
					return
				}
			}
		}()

		require.NoError(t, client.Init(5*time.Second))

		vote := &types.Vote{Type: types.PrecommitType, Height: 1, ValidatorAddress: makeAddr(t, 0x55)}
		took, err := within(t, func() error { return client.SignVote("test-chain", vote) })
		if err == nil {
			assert.Equal(t, signature, vote.Signature)
		}
		return took, err
	}

	t.Run("response sent one byte at a time fails within one deadline", func(t *testing.T) {
		t.Parallel()

		// Each byte arrives half a deadline after the one before, inside the
		// per-read deadline, so only a deadline on the whole read ends it
		took, err := signVote(t, &slowWriteConn{gap: timeout / 2})
		assert.ErrorIs(t, err, os.ErrDeadlineExceeded)
		assert.Less(t, took, 2*timeout) // one deadline, plus slack for the scheduler
	})

	t.Run("response sent within the deadline is signed", func(t *testing.T) {
		t.Parallel()

		_, err := signVote(t, &slowWriteConn{delay: timeout / 2})
		assert.NoError(t, err)
	})
}
