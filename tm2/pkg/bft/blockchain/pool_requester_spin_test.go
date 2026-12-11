//go:build unix

package blockchain

import (
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	p2pTypes "github.com/gnolang/gno/tm2/pkg/p2p/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// processCPUTime returns the process's user+system CPU time.
func processCPUTime(t *testing.T) time.Duration {
	t.Helper()
	var ru syscall.Rusage
	require.NoError(t, syscall.Getrusage(syscall.RUSAGE_SELF, &ru))
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// spinTestChildEnv marks the process TestBlockPoolPeerHeightClaimDoesNotSpin
// runs its measurement in.
const spinTestChildEnv = "BLOCKCHAIN_SPIN_TEST_CHILD"

// TestBlockPoolPeerHeightClaimDoesNotSpin measures process CPU while every
// height up to the peer's claim already has a requester.
func TestBlockPoolPeerHeightClaimDoesNotSpin(t *testing.T) {
	// The CPU reading is process-wide, and goroutines other tests leave
	// running count toward it, so the test runs alone in a process of its own.
	if os.Getenv(spinTestChildEnv) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestBlockPoolPeerHeightClaimDoesNotSpin$", "-test.count=1")
		cmd.Env = append(os.Environ(), spinTestChildEnv+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}

	pool, _ := startPool(t)
	pool.SetPeerHeight(p2pTypes.ID("peer"), 3)

	time.Sleep(100 * time.Millisecond) // let the routine create requesters 1 to 3

	before := processCPUTime(t)
	time.Sleep(400 * time.Millisecond)
	spent := processCPUTime(t) - before

	assert.Less(t, spent, 100*time.Millisecond,
		"the requesters routine burned %s of CPU in a 400ms window with nothing to request", spent)
}
