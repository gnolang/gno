package state_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/bft/mempool/mock"
	sm "github.com/gnolang/gno/tm2/pkg/bft/state"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/log"
)

// withCommitOutsideBody returns state with the parameter set to on, on a copy
// of its block parameters.
func withCommitOutsideBody(state sm.State, on bool) sm.State {
	block := *state.ConsensusParams.Block
	block.CommitOutsideBody = on
	state.ConsensusParams.Block = &block
	return state
}

// Under CommitOutsideBody the state makes, validates and applies blocks whose
// parts hold a LastCommitRef, and refuses the form the parameter does not name,
// either way.
func TestValidateBlockCommitOutsideBody(t *testing.T) {
	t.Parallel()

	proxyApp := newTestApp()
	require.NoError(t, proxyApp.Start())
	defer proxyApp.Stop()

	state, stateDB, privVals := makeState(3, 1)
	state = withCommitOutsideBody(state, true)
	sm.SaveState(stateDB, state)
	blockExec := sm.NewBlockExecutor(stateDB, log.NewTestingLogger(t), proxyApp.Consensus(), mock.Mempool{})

	lastCommit := types.NewCommit(types.BlockID{}, nil)
	for height := int64(1); height <= 4; height++ {
		proposer := state.Validators.GetProposer().Address

		block, parts := state.MakeBlock(height, makeTxs(height), lastCommit, proposer)
		require.NotNil(t, block.LastCommitRef, "height %d", height)
		require.NoError(t, state.ValidateBlock(block), "height %d", height)

		// The same block with its commit in its parts.
		legacy, _ := withCommitOutsideBody(state, false).MakeBlock(height, makeTxs(height), lastCommit, proposer)
		legacy.ConsensusHash = block.ConsensusHash
		require.Nil(t, legacy.LastCommitRef)
		require.Equal(t, block.Hash(), legacy.Hash())
		require.ErrorContains(t, state.ValidateBlock(legacy), "wrong Block.LastCommitRef", "height %d", height)

		// And the block with a ref on a chain that has the parameter off.
		off := withCommitOutsideBody(state, false)
		withRef, _ := off.MakeBlock(height, makeTxs(height), lastCommit, proposer)
		withRef.LastCommitRef = types.NewCommitRef(lastCommit)
		require.ErrorContains(t, off.ValidateBlock(withRef), "wrong Block.LastCommitRef", "height %d", height)

		blockID := types.BlockID{Hash: block.Hash(), PartsHeader: parts.Header()}
		var err error
		state, err = blockExec.ApplyBlock(state, blockID, block)
		require.NoError(t, err, "height %d", height)
		lastCommit, err = makeValidCommit(height, blockID, state.Validators, privVals)
		require.NoError(t, err)
	}
}

// The parameter set by one block's EndBlock takes effect in the next block.
func TestCommitOutsideBodyAppliesFromNextBlock(t *testing.T) {
	t.Parallel()

	state, _, _ := makeState(1, 1)
	params := withCommitOutsideBody(state, true).ConsensusParams

	header, blockID, responses := makeHeaderPartsResponsesParams(state, params)
	next, err := sm.UpdateState(state, blockID, &header, responses)
	require.NoError(t, err)

	require.Nil(t, makeBlock(state, 1).LastCommitRef)
	require.NotNil(t, makeBlock(next, 2).LastCommitRef)
}
