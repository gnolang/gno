package p2p

import (
	"context"
	"net"
	"testing"
	"time"

	p2pcfg "github.com/gnolang/gno/tm2/pkg/p2p/config"
	"github.com/stretchr/testify/require"
)

// TestMakeConnectedPeersAllowsOneIP checks that a cluster transport takes more
// inbound handshakes from the loopback address than the per-IP bound allows,
// since every node of the cluster dials from it.
func TestMakeConnectedPeersAllowsOneIP(t *testing.T) {
	t.Parallel()

	_, ts := MakeConnectedPeers(t, context.Background(), TestingConfig{
		P2PCfg: p2pcfg.DefaultP2PConfig(),
		Count:  1,
	})
	na := ts[0].NetAddress()
	addr := na.DialString()

	// More than maxInboundHandshakesPerIP, which
	// TestMaxInboundHandshakesPerIPUnderClusterDials keeps under 5: each gets
	// the handshake key
	for range 5 {
		c, err := net.Dial("tcp", addr)
		require.NoError(t, err)
		t.Cleanup(func() { _ = c.Close() })

		require.NoError(t, c.SetReadDeadline(time.Now().Add(time.Second)))
		n, err := c.Read(make([]byte, 1))
		require.NoError(t, err)
		require.Positive(t, n)
	}
}
