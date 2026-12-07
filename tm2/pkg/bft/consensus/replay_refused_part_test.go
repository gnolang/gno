package consensus

import (
	"testing"

	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/crypto/merkle"
	"github.com/stretchr/testify/require"
)

// TestStateReplaysLogHoldingRefusedParts restarts a node from a log an older
// binary could have written, holding parts Part.ValidateBasic now refuses ahead
// of the proposal's own: the replay hands every message to handleMsg as that
// binary did, so the node still completes the block and keeps its lock.
func TestStateReplaysLogHoldingRefusedParts(t *testing.T) {
	t.Parallel()

	cs1, vss := randConsensusState(4)
	caller := vss[0]
	height := cs1.Height
	// 64-byte parts cut the block into several, so swappedIndex lands inside the
	// set and reaches AddPart's index check, not its range check.
	blockID, msgs := proposedRoundOne(t, cs1, vss, func(b *types.Block) *types.PartSet {
		return b.MakePartSet(64)
	})
	own := msgs[1].Msg.(*BlockPartMessage)
	require.Greater(t, own.Part.Proof.Total, 1)

	otherBytes := *own.Part
	otherBytes.Bytes = []byte("other bytes")
	swappedIndex := *own.Part
	swappedIndex.Index++
	_, proofs := merkle.SimpleProofsFromByteSlices(make([][]byte, types.MaxBlockPartsCount+1))
	pastLargestBlock := &types.Part{Proof: *proofs[0]}

	refused := []msgInfo{msgs[0]}
	for _, part := range []*types.Part{&otherBytes, &swappedIndex, pastLargestBlock} {
		require.Error(t, part.ValidateBasic())
		refused = append(refused, msgInfo{&BlockPartMessage{Height: own.Height, Round: own.Round, Part: part}, "some peer"})
	}
	msgs = append(refused, msgs[1:]...)
	msgs = append(msgs,
		msgInfo{&VoteMessage{signVote(caller, types.PrevoteType, blockID.Hash, blockID.PartsHeader)}, ""},
		msgInfo{&VoteMessage{signVote(caller, types.PrecommitType, blockID.Hash, blockID.PartsHeader)}, ""},
	)

	restartFromWAL(t, cs1, msgs)
	defer func() {
		cs1.Stop()
		cs1.Wait()
	}()

	rs := cs1.GetRoundState()
	require.Equal(t, height, rs.Height)
	require.True(t, rs.ProposalBlockParts.IsComplete(), "the proposal's parts")
	require.Equal(t, 1, rs.LockedRound)
	require.True(t, rs.LockedBlock.HashesTo(blockID.Hash), "the locked block")
}
