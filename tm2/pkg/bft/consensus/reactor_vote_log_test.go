package consensus

import (
	"bytes"
	"io"
	"log/slog"
	"strings"
	"testing"

	cstypes "github.com/gnolang/gno/tm2/pkg/bft/consensus/types"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/bitarray"
	"github.com/gnolang/gno/tm2/pkg/internal/logtest"
	p2pTesting "github.com/gnolang/gno/tm2/pkg/internal/p2p"
	"github.com/stretchr/testify/require"
)

// maxVoteLogLine bounds the line logged for one vote sent to a peer.
const maxVoteLogLine = 1 << 10

// TestPickSendVoteBoundsLogOfPeerState gives a peer state the widest bit arrays
// a peer's valid messages set, then sends it a vote at debug level, through the
// loggers gnoland builds, JSON and console, and slog's text handler.
func TestPickSendVoteBoundsLogOfPeerState(t *testing.T) {
	t.Parallel()

	for format, tc := range map[string]struct {
		logger func(io.Writer) *slog.Logger
		where  string // the peer's height, round and step as the line gives them
		votes  string // the votes the peer is known to have, one bit per local validator
	}{
		"json": {
			logtest.ZapJSON,
			`"peerHeight":1,"peerRound":0,"peerStep":"RoundStepPropose"`,
			`"peerPrevotes":"BA{1:_}","peerPrecommits":"BA{1:_}"`,
		},
		"console": {
			logtest.ZapConsole,
			`"peerHeight": 1, "peerRound": 0, "peerStep": "RoundStepPropose"`,
			`"peerPrevotes": "BA{1:_}", "peerPrecommits": "BA{1:_}"`,
		},
		"text": {
			func(w io.Writer) *slog.Logger {
				return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
			},
			"peerHeight=1 peerRound=0 peerStep=RoundStepPropose",
			"peerPrevotes=BA{1:_} peerPrecommits=BA{1:_}",
		},
	} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()

			cs, vss := randConsensusState(1)
			vss[0].Height = 1
			votes := types.NewVoteSet(cs.state.ChainID, 1, 0, types.PrevoteType, cs.Validators)
			_, err := votes.AddVote(signVote(vss[0], types.PrevoteType, nil, types.PartSetHeader{}))
			require.NoError(t, err)

			peer := p2pTesting.NewPeer(t)
			defer peer.Stop()

			var logged bytes.Buffer
			ps := NewPeerState(peer).SetLogger(tc.logger(&logged))

			hash := bytes.Repeat([]byte{1}, 32)
			proposal := &ProposalMessage{Proposal: &types.Proposal{
				Type:      types.ProposalType,
				Height:    1,
				Round:     0,
				POLRound:  0,
				BlockID:   types.BlockID{Hash: hash, PartsHeader: types.PartSetHeader{Total: 1, Hash: hash}},
				Signature: []byte{1},
			}}
			pol := &ProposalPOLMessage{Height: 1, ProposalPOLRound: 0, ProposalPOL: bitarray.NewBitArray(types.MaxVotesCount)}
			validBlock := &NewValidBlockMessage{
				Height:           1,
				Round:            0,
				BlockPartsHeader: types.PartSetHeader{Total: types.MaxBlockPartsCount, Hash: hash},
				BlockParts:       bitarray.NewBitArray(types.MaxBlockPartsCount),
			}
			for _, msg := range []ConsensusMessage{proposal, pol, validBlock} {
				require.NoError(t, msg.ValidateBasic())
			}

			// The order Receive applies them in when the peer sends them so.
			ps.ApplyNewRoundStepMessage(&NewRoundStepMessage{Height: 1, Round: 0, Step: cstypes.RoundStepPropose, LastCommitRound: -1})
			ps.SetHasProposal(proposal.Proposal)
			ps.ApplyProposalPOLMessage(pol)
			ps.ApplyNewValidBlockMessage(validBlock)

			prs := ps.GetRoundState()
			require.Equal(t, types.MaxVotesCount, prs.ProposalPOL.Size())
			require.Equal(t, types.MaxBlockPartsCount, prs.ProposalBlockParts.Size())

			require.True(t, ps.PickSendVote(votes))

			var found bool
			for line := range strings.SplitSeq(logged.String(), "\n") {
				if !strings.Contains(line, "Sending vote message") {
					continue
				}
				found = true
				require.LessOrEqual(t, len(line), maxVoteLogLine)
				require.Contains(t, line, string(peer.ID()))
				require.Contains(t, line, votes.GetByIndex(0).String(), "the line names the vote sent")
				require.Contains(t, line, tc.where, "the line names the peer's height, round and step as its own")
				require.Contains(t, line, tc.votes, "the line names the votes the peer is known to have")
			}
			require.True(t, found, "no vote line logged")
		})
	}
}

// TestSetHasVoteLogsOnlyAtDebugLevel marks a vote as known to a peer: through a
// logger at info level the call allocates nothing for its dropped debug line,
// and through one at debug level it writes that line.
func TestSetHasVoteLogsOnlyAtDebugLevel(t *testing.T) {
	// Not parallel: AllocsPerRun counts every goroutine's allocations.
	peer := p2pTesting.NewPeer(t)
	defer peer.Stop()

	vote := &types.Vote{Height: 1, Round: 0, Type: types.PrevoteType, ValidatorIndex: 0}
	newPeerState := func(w io.Writer, level slog.Level) *PeerState {
		ps := NewPeerState(peer).SetLogger(slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})))
		// The peer sits at the vote's height and round with its vote bit
		// arrays built, so SetHasVote sets the vote's bit.
		ps.ApplyNewRoundStepMessage(&NewRoundStepMessage{Height: 1, Round: 0, Step: cstypes.RoundStepPropose, LastCommitRound: -1})
		ps.EnsureVoteBitArrays(1, 1)
		return ps
	}

	info := newPeerState(io.Discard, slog.LevelInfo)
	require.Zero(t, testing.AllocsPerRun(100, func() { info.SetHasVote(vote) }))
	require.True(t, info.GetRoundState().Prevotes.GetIndex(0))

	var logged bytes.Buffer
	newPeerState(&logged, slog.LevelDebug).SetHasVote(vote)
	require.Contains(t, logged.String(), "msg=setHasVote")
}
