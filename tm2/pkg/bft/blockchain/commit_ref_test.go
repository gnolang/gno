package blockchain

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	cfg "github.com/gnolang/gno/tm2/pkg/bft/config"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	p2pTesting "github.com/gnolang/gno/tm2/pkg/internal/p2p"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/p2p"
)

// A node fast-syncs a chain whose blocks have a LastCommitRef: each block
// response carries the commit beside the block, and the node stores the same
// parts and the same commits as the node it syncs from.
func TestFastSyncBlocksWithCommitRef(t *testing.T) {
	t.Parallel()

	config, _ = cfg.ResetTestRoot("blockchain_reactor_test")
	defer os.RemoveAll(config.RootDir)
	genDoc, privVals := randGenesisDoc(1, false, 30)
	genDoc.ConsensusParams = types.DefaultConsensusParams()
	genDoc.ConsensusParams.Block.CommitOutsideBody = true

	const maxBlockHeight = 20

	var (
		reactorPairs = make([]BlockchainReactorPair, 2)
		options      = make(map[int][]p2p.SwitchOption)
	)
	for i := range reactorPairs {
		height := int64(0)
		if i == 0 {
			height = maxBlockHeight
		}
		reactorPairs[i] = newBlockchainReactor(log.NewTestingLogger(t), genDoc, privVals, height)
		options[i] = []p2p.SwitchOption{
			p2p.WithReactor("BLOCKCHAIN", reactorPairs[i].reactor),
		}
	}

	ctx, cancelFn := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelFn()

	p2pTesting.MakeConnectedPeers(t, ctx, p2pTesting.TestingConfig{
		Count:         2,
		P2PCfg:        config.P2P,
		SwitchOptions: options,
		Channels:      []byte{BlockchainChannel},
	})
	defer func() {
		for _, r := range reactorPairs {
			r.reactor.Stop()
			r.app.Stop()
		}
	}()

	source, syncer := reactorPairs[0].reactor.store, reactorPairs[1].reactor.store
	require.Eventually(t, reactorPairs[1].reactor.pool.IsCaughtUp,
		30*time.Second, 10*time.Millisecond, "the syncing node did not catch up")
	// The last block is verified by the commit in the one after it.
	require.Equal(t, int64(maxBlockHeight-1), syncer.Height())

	for height := int64(1); height <= syncer.Height(); height++ {
		want, got := source.LoadBlock(height), syncer.LoadBlock(height)
		require.NotNil(t, got.LastCommitRef, "height %d", height)
		require.NoError(t, got.ValidateBasic(), "height %d", height)
		assert.Equal(t, source.LoadBlockMeta(height).BlockID, syncer.LoadBlockMeta(height).BlockID, "height %d", height)
		assert.Equal(t, want.LastCommit.Hash(), got.LastCommit.Hash(), "height %d", height)
		for i := range syncer.LoadBlockMeta(height).BlockID.PartsHeader.Total {
			for _, precommit := range got.LastCommit.Precommits {
				require.False(t, bytes.Contains(syncer.LoadBlockPart(height, i).Bytes, precommit.Signature),
					"the stored parts of height %d hold a signature", height)
			}
		}
	}
}

// A block response for the largest block with a LastCommitRef, beside the
// largest commit such a ref names, fits maxMsgSize: consensus-param validation
// keeps MaxOutsideCommitBytes of MaxBlockDataBytesLimit free for the commit.
func TestMaxMsgSizeFitsLargestBlockWithCommitRef(t *testing.T) {
	t.Parallel()

	sig := &types.CommitSig{Type: types.PrecommitType, Height: 1, Signature: make([]byte, types.MaxSignatureSize)}
	for len(amino.MustMarshal(sig)) < types.MaxVoteBytes {
		sig.BlockID.Hash = append(sig.BlockID.Hash, 0xff)
	}
	precommits := make([]*types.CommitSig, types.MaxVotesCount)
	for i := range precommits {
		precommits[i] = sig
	}
	commit := types.NewCommit(types.BlockID{Hash: make([]byte, 32)}, precommits)

	const txSize = 1 << 16
	maxDataBytes := types.MaxBlockDataBytesLimit - types.MaxOutsideCommitBytes
	params := types.DefaultConsensusParams()
	params.Block.CommitOutsideBody = true
	params.Block.MaxDataBytes = maxDataBytes
	require.NoError(t, types.ValidateConsensusParams(params))

	makeBlock := func(txs []types.Tx) *types.Block {
		block := types.MakeBlock(2, txs, commit)
		block.LastBlockID = commit.BlockID
		block.LastCommitRef = types.NewCommitRef(commit)
		return block
	}
	txs := make([]types.Tx, maxDataBytes/(txSize+8))
	for i := range txs {
		txs[i] = make(types.Tx, txSize)
	}
	for int64(makeBlock(txs).MakePartSet(types.BlockPartSizeBytes).ByteSize()) > maxDataBytes {
		txs = txs[:len(txs)-1]
	}
	block := makeBlock(txs)
	require.Greater(t, int64(block.MakePartSet(types.BlockPartSizeBytes).ByteSize()), maxDataBytes-2*txSize,
		"test setup: the block must fill MaxDataBytes")

	msgBytes := amino.MustMarshalAny(&bcBlockResponseMessage{Block: block})
	t.Logf("block parts %d bytes, commit %d bytes, block-response message %d bytes, maxMsgSize %d bytes",
		block.MakePartSet(types.BlockPartSizeBytes).ByteSize(), len(amino.MustMarshal(commit)), len(msgBytes), maxMsgSize)
	require.LessOrEqual(t, len(msgBytes), maxMsgSize)

	decoded, err := decodeMsg(msgBytes)
	require.NoError(t, err)
	require.NotNil(t, decoded.(*bcBlockResponseMessage).Block.LastCommit, "the response carries the commit beside the block")
}
