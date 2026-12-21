//go:build unix

package p2p

import (
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTransportFollowsSoftNoFileLimit checks that a new transport sets the
// handshake bound to a quarter of the soft descriptor limit. Not parallel: the
// limit is lowered for the whole process while it runs.
func TestTransportFollowsSoftNoFileLimit(t *testing.T) {
	var limit syscall.Rlimit
	require.NoError(t, syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit))
	if limit.Max < 400 {
		t.Skipf("hard descriptor limit %d is under 400", limit.Max)
	}

	lowered := limit
	lowered.Cur = 400
	require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_NOFILE, &lowered))
	t.Cleanup(func() { require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit)) })

	tr := newLoopbackTransport(t, "dev", "server")

	assert.Equal(t, 100, tr.handshakeBound)
}
