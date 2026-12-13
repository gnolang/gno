package store

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	tmtime "github.com/gnolang/gno/tm2/pkg/bft/types/time"
	"github.com/gnolang/gno/tm2/pkg/log"
)

// A block with a LastCommitRef is stored without its commit in its parts, and
// loads back with the commit SaveBlock stored beside them.
func TestBlockStoreSaveLoadBlockWithCommitRef(t *testing.T) {
	t.Parallel()

	state, bs, cleanup := makeStateAndBlockStore(log.NewNoopLogger())
	defer cleanup()
	params := *state.ConsensusParams.Block
	params.CommitOutsideBody = true
	state.ConsensusParams.Block = &params

	// The chain's first block follows an empty commit, stored as no bytes.
	first := makeBlock(1, state, types.NewCommit(types.BlockID{}, nil))
	require.NotNil(t, first.LastCommitRef)
	bs.SaveBlock(first, first.MakePartSet(types.BlockPartSizeBytes), makeTestCommit(1, tmtime.Now()))
	loaded := bs.LoadBlock(1)
	require.NoError(t, loaded.ValidateBasic())
	require.Empty(t, loaded.LastCommit.Precommits)

	state.LastBlockID = types.BlockID{
		Hash:        first.Hash(),
		PartsHeader: first.MakePartSet(types.BlockPartSizeBytes).Header(),
	}
	commit := types.NewCommit(state.LastBlockID, []*types.CommitSig{{
		Type:      types.PrecommitType,
		Height:    1,
		Timestamp: tmtime.Now(),
		BlockID:   state.LastBlockID,
		Signature: bytes.Repeat([]byte{0xab}, 64),
	}})
	block := makeBlock(2, state, commit)
	require.NotNil(t, block.LastCommitRef)
	parts := block.MakePartSet(types.BlockPartSizeBytes)
	bs.SaveBlock(block, parts, makeTestCommit(2, tmtime.Now()))

	for i := range parts.Total() {
		require.NotContains(t, string(bs.LoadBlockPart(2, i).Bytes), string(commit.Precommits[0].Signature),
			"the stored parts hold the signature")
	}

	loaded = bs.LoadBlock(2)
	require.NotNil(t, loaded)
	require.NoError(t, loaded.ValidateBasic())
	assert.Equal(t, block.Hash(), loaded.Hash())
	assert.Equal(t, commit.Precommits[0].Signature, loaded.LastCommit.Precommits[0].Signature)
	assert.Equal(t, commit.Hash(), bs.LoadBlockCommit(1).Hash())
	assert.Equal(t, parts.Header(), loaded.MakePartSet(types.BlockPartSizeBytes).Header())

	// Without the commit record the block is not whole.
	require.NoError(t, bs.db.Delete(calcBlockCommitKey(1)))
	_, _, panicErr := doFn(func() (any, error) { return bs.LoadBlock(2), nil })
	require.ErrorContains(t, panicErr, "the stored commit is not the one the LastCommitRef")
}

// Parts that hold the commit and, past the block's end, a field that decodes as
// a LastCommitRef load as the block consensus committed: without a ref. Such
// parts decoded as a block with a trailing field before the ref existed.
func TestBlockStoreLoadBlockIgnoresStrayCommitRef(t *testing.T) {
	t.Parallel()

	state, bs, cleanup := makeStateAndBlockStore(log.NewNoopLogger())
	defer cleanup()

	block := makeBlock(1, state, types.NewCommit(types.BlockID{}, nil))
	bz := append(amino.MustMarshal(block), 0x22, 0x00)
	parts := types.NewPartSetFromData(append(binary.AppendUvarint(nil, uint64(len(bz))), bz...), types.BlockPartSizeBytes)
	bs.SaveBlock(block, parts, makeTestCommit(1, tmtime.Now()))

	loaded := bs.LoadBlock(1)
	require.NotNil(t, loaded)
	require.Nil(t, loaded.LastCommitRef)
	require.NoError(t, loaded.ValidateBasic())
	assert.Equal(t, block.Hash(), loaded.Hash())
}
