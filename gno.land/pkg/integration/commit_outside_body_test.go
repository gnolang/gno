package integration

import (
	"context"
	"testing"
	"time"

	"github.com/gnolang/gno/gnovm/pkg/gnoenv"
	rpcclient "github.com/gnolang/gno/tm2/pkg/bft/rpc/client"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/stretchr/testify/require"
)

// A gno.land node on a chain with Block.CommitOutsideBody makes blocks, and
// serves each with the commit its LastCommitRef names: /block returns the
// commit in last_commit as before, and /commit the same one as canonical.
func TestNodeCommitOutsideBody(t *testing.T) {
	cfg := TestingMinimalNodeConfig(gnoenv.RootDir())
	cfg.TMConfig.Consensus.CreateEmptyBlocks = true
	cfg.Genesis.ConsensusParams.Block.CommitOutsideBody = true

	n, remote := TestingInMemoryNode(t, log.NewNoopLogger(), cfg)
	defer n.Stop()

	cli, err := rpcclient.NewHTTPClient(remote)
	require.NoError(t, err)
	ctx := context.Background()

	const heights = 4
	require.Eventually(t, func() bool {
		status, err := cli.Status(ctx, nil)
		return err == nil && status.SyncInfo.LatestBlockHeight >= heights
	}, 30*time.Second, 50*time.Millisecond, "the node did not reach height %d", heights)

	for height := int64(1); height <= heights; height++ {
		res, err := cli.Block(ctx, &height)
		require.NoError(t, err)
		block := res.Block
		require.NotNil(t, block.LastCommitRef, "height %d", height)
		require.NotNil(t, block.LastCommit, "height %d", height)
		require.NoError(t, block.ValidateBasic(), "height %d", height)
		require.Equal(t, res.BlockMeta.BlockID.PartsHeader, block.MakePartSet(types.BlockPartSizeBytes).Header(), "height %d", height)

		if height == 1 {
			require.Empty(t, block.LastCommit.Precommits)
			continue
		}
		require.Len(t, block.LastCommit.Precommits, 1)
		last := height - 1
		commit, err := cli.Commit(ctx, &last)
		require.NoError(t, err)
		require.True(t, commit.CanonicalCommit)
		require.Equal(t, block.LastCommitHash, commit.Commit.Hash(), "height %d", height)
	}
}
