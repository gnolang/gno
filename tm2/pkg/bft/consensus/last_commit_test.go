package consensus

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/bft/abci/example/counter"
	cfg "github.com/gnolang/gno/tm2/pkg/bft/config"
	cstypes "github.com/gnolang/gno/tm2/pkg/bft/consensus/types"
	sm "github.com/gnolang/gno/tm2/pkg/bft/state"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/bitarray"
	"github.com/gnolang/gno/tm2/pkg/crypto/merkle"
	dbm "github.com/gnolang/gno/tm2/pkg/db"
	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/events"
	"github.com/gnolang/gno/tm2/pkg/log"
	p2pmock "github.com/gnolang/gno/tm2/pkg/p2p/mock"
)

// commitOutsideGenesis returns a genesis for a chain of n validators with
// Block.CommitOutsideBody on.
func commitOutsideGenesis(n int) (*types.GenesisDoc, []types.PrivValidator) {
	genDoc, privVals := randGenesisDoc(n, false, 10)
	genDoc.ConsensusParams = types.DefaultConsensusParams()
	genDoc.ConsensusParams.Block.CommitOutsideBody = true
	return genDoc, privVals
}

// commitOutsideState is randConsensusState on a chain with
// Block.CommitOutsideBody on, and a propose timeout no test waits out.
func commitOutsideState(t *testing.T, n int) (*ConsensusState, []*validatorStub) {
	t.Helper()

	cs, vss, _ := restartableCommitOutsideState(t, n)
	return cs, vss
}

// restartableCommitOutsideState is commitOutsideState with a function that
// returns the node as it comes back after a stop: a new consensus state over
// the same databases, application and WAL.
func restartableCommitOutsideState(t *testing.T, n int) (*ConsensusState, []*validatorStub, func() *ConsensusState) {
	t.Helper()

	genDoc, privVals := commitOutsideGenesis(n)
	state, err := sm.MakeGenesisState(genDoc)
	require.NoError(t, err)
	require.True(t, state.ConsensusParams.Block.CommitOutsideBody)

	thisConfig, _ := cfg.ResetTestRoot("consensus_last_commit_test")
	t.Cleanup(func() { os.RemoveAll(thisConfig.RootDir) })
	thisConfig.Consensus.TimeoutPropose = time.Minute
	ensureDir(filepath.Dir(thisConfig.Consensus.WalFile()), 0o700)
	var (
		app = counter.NewCounterApplication(true)
		db  = memdb.NewMemDB()
	)
	cs := newConsensusStateWithConfigAndBlockStore(thisConfig, state, privVals[0], app, db)

	vss := make([]*validatorStub, n)
	for i := range n {
		vss[i] = NewValidatorStub(privVals[i], i)
	}
	incrementHeight(vss[1:]...)
	return cs, vss, func() *ConsensusState {
		return newConsensusStateWithConfigAndBlockStore(thisConfig, sm.LoadState(db), privVals[0], app, db)
	}
}

// heightTwo is a block for height 2 that the proposer of round 0 made over a
// commit of height 1 the node under test does not hold as it stands.
type heightTwo struct {
	commit *types.Commit
	block  *types.Block
	parts  *types.PartSet
}

// commitHeightOneWithout takes cs1, the proposer at height 1 round 0, through
// height 1 on the precommits of the second and third validators only, and
// returns the block the second validator proposes at height 2. Its commit
// holds the fourth validator's precommit, which cs1 never saw, and, with
// resign, a second signature of the third validator's precommit in place of
// the one cs1 holds.
func commitHeightOneWithout(t *testing.T, cs1 *ConsensusState, vss []*validatorStub, newRoundCh, voteCh <-chan events.Event, resign bool) heightTwo {
	t.Helper()

	ensureNewRound(newRoundCh, 1, 0)
	ensurePrevote(voteCh, 1, 0)
	rs := cs1.GetRoundState()
	hash, header := rs.ProposalBlock.Hash(), rs.ProposalBlockParts.Header()
	signAddVotes(cs1, types.PrevoteType, hash, header, vss[1:]...)
	ensurePrecommit(voteCh, 1, 0)

	held := signVotes(types.PrecommitType, hash, header, vss[1], vss[2])
	unseen := signVote(vss[3], types.PrecommitType, hash, header)
	resigned := signVote(vss[2], types.PrecommitType, hash, header)
	resigned.Timestamp = held[1].Timestamp.Add(time.Millisecond)
	require.NoError(t, vss[2].SignVote(config.ChainID(), resigned))
	require.NotEqual(t, held[1].Signature, resigned.Signature)

	addVotes(cs1, held...)
	ensureNewRound(newRoundCh, 2, 0)
	incrementHeight(vss[1:]...)

	seen := cs1.blockStore.LoadSeenCommit(1)
	require.Nil(t, seen.Precommits[3], "test setup: the node must not hold the fourth precommit")
	sigs := append([]*types.CommitSig(nil), seen.Precommits...)
	sigs[3] = unseen.CommitSig()
	if resign {
		sigs[2] = resigned.CommitSig()
	}
	next := heightTwo{commit: types.NewCommit(seen.BlockID, sigs)}

	state := cs1.GetState()
	require.Equal(t, vss[1].PubKey().Address(), cs1.GetRoundState().Validators.GetProposer().Address)
	next.block, next.parts = state.MakeBlock(2, nil, next.commit, vss[1].PubKey().Address())
	require.NotNil(t, next.block.LastCommitRef)
	require.NoError(t, state.ValidateBlock(next.block))
	return next
}

// propose has the second validator propose the block to cs1 at height 2 round 0.
func (next heightTwo) propose(t *testing.T, cs1 *ConsensusState, vs *validatorStub) {
	t.Helper()

	proposal := types.NewProposal(2, 0, -1, types.BlockID{Hash: next.block.Hash(), PartsHeader: next.parts.Header()})
	require.NoError(t, vs.SignProposal(config.ChainID(), proposal))
	require.NoError(t, cs1.SetProposalAndBlock(proposal, next.block, next.parts, "some peer"))
}

// serve returns the messages a peer holding the block answers a request for
// want with, through the reactor's own serving code.
func (next heightTwo) serve(t *testing.T, want *bitarray.BitArray) []*LastCommitSigMessage {
	t.Helper()

	ps := NewPeerState(nil)
	ps.PRS.Height = 2
	ps.setLastCommitRequest(&LastCommitRequestMessage{Height: 2, LastCommitHash: next.block.LastCommitHash, Want: want})
	load := func(height int64, hash []byte) *types.Commit {
		require.Equal(t, int64(2), height)
		require.Equal(t, next.block.LastCommitHash, hash)
		return next.commit
	}
	var msgs []*LastCommitSigMessage
	for {
		msg, request := ps.nextLastCommitSig(time.Now(), time.Hour, load)
		if msg == nil {
			return msgs
		}
		require.NoError(t, msg.ValidateBasic())
		again, _ := ps.nextLastCommitSig(time.Now(), time.Hour, load)
		require.Same(t, msg.Sig, again.Sig, "a precommit not counted as sent must stay next")
		ps.sentLastCommitSig(request)
		msgs = append(msgs, msg)
	}
}

// waitForWant returns what cs1 asks peers for once that is count precommits.
func waitForWant(t *testing.T, cs1 *ConsensusState, count int) *bitarray.BitArray {
	t.Helper()

	var want *bitarray.BitArray
	require.Eventually(t, func() bool {
		_, _, want = cs1.lastCommitWant()
		return countBits(want) == count
	}, 10*time.Second, 5*time.Millisecond, "the node does not ask for %d precommits", count)
	return want
}

// A node that lacks a precommit of the commit a proposal block names holds no
// block and asks for that precommit alone; it takes it only with a proof to
// Header.LastCommitHash, and then prevotes the block.
func TestStateFetchesLastCommitSigBeforePrevote(t *testing.T) {
	t.Parallel()

	cs1, vss := commitOutsideState(t, 4)
	newRoundCh := subscribe(cs1.evsw, cstypes.EventNewRound{})
	voteCh := subscribeToVoter(cs1, cs1.privValidator.PubKey().Address())

	startFrom(cs1, 1, 0)
	defer func() {
		cs1.Stop()
		cs1.Wait()
	}()

	next := commitHeightOneWithout(t, cs1, vss, newRoundCh, voteCh, false)
	next.propose(t, cs1, vss[1])

	want := waitForWant(t, cs1, 1)
	require.True(t, want.GetIndex(3))
	require.Nil(t, cs1.GetRoundState().ProposalBlock, "the node holds a block without its commit")

	msgs := next.serve(t, want)
	require.Len(t, msgs, 1)
	require.Equal(t, 3, msgs[0].Proof.Index)

	// Not the precommit the proposer hashed: another signature under the proof.
	forged := *msgs[0]
	other := signVote(vss[3], types.PrecommitType, next.commit.BlockID.Hash, next.commit.BlockID.PartsHeader)
	other.Height = 1
	other.Timestamp = forged.Sig.Timestamp.Add(time.Millisecond)
	require.NoError(t, vss[3].SignVote(config.ChainID(), other))
	forged.Sig = other.CommitSig()
	cs1.peerMsgQueue <- msgInfo{&forged, "some peer"}
	// Nor one at another index under the proof of this one.
	moved := *msgs[0]
	moved.Proof.Index = 2
	cs1.peerMsgQueue <- msgInfo{&moved, "some peer"}
	ensureNoNewEvent(voteCh, 200*time.Millisecond, "the node voted on a block whose commit it cannot have")
	require.Equal(t, 1, countBits(waitForWant(t, cs1, 1)))

	cs1.peerMsgQueue <- msgInfo{msgs[0], "some peer"}
	ensurePrevote(voteCh, 2, 0)
	validatePrevote(cs1, 0, vss[0], next.block.Hash())

	rs := cs1.GetRoundState()
	require.NotNil(t, rs.ProposalBlock)
	require.Equal(t, next.commit.Hash(), rs.ProposalBlock.LastCommit.Hash())
	_, _, want = cs1.lastCommitWant()
	require.Nil(t, want)
	drainEvents(t, newRoundCh, voteCh)
}

// A node waiting in the commit step for a block whose commit holds another
// signature of a precommit than the one the node holds finds that out once it
// lacks no precommit, asks for all of them, and commits the block with the
// proposer's commit stored beside it.
func TestStateFetchesWholeLastCommitInCommitStep(t *testing.T) {
	t.Parallel()

	cs1, vss := commitOutsideState(t, 4)
	newRoundCh := subscribe(cs1.evsw, cstypes.EventNewRound{})
	voteCh := subscribeToVoter(cs1, cs1.privValidator.PubKey().Address())

	startFrom(cs1, 1, 0)
	defer func() {
		cs1.Stop()
		cs1.Wait()
	}()

	next := commitHeightOneWithout(t, cs1, vss, newRoundCh, voteCh, true)
	drainEvents(t, voteCh)
	validBlockCh := subscribe(cs1.evsw, cstypes.EventNewValidBlock{})

	// +2/3 precommit the block before the node has it.
	signAddVotes(cs1, types.PrecommitType, next.block.Hash(), next.parts.Header(), vss[1:]...)
	ensureNewValidBlock(validBlockCh, 2, 0)
	drainEvents(t, validBlockCh)
	for i := range next.parts.Total() {
		require.NoError(t, cs1.AddProposalBlockPart(2, 0, next.parts.GetPart(i), "some peer"))
	}

	want := waitForWant(t, cs1, 1)
	require.True(t, want.GetIndex(3))
	for _, msg := range next.serve(t, want) {
		cs1.peerMsgQueue <- msgInfo{msg, "some peer"}
	}

	// The node's own copy of the third precommit is not the proposer's.
	want = waitForWant(t, cs1, 3)
	require.False(t, want.GetIndex(3), "the node asks again for a precommit it has a proof of")
	msgs := next.serve(t, want)
	require.Len(t, msgs, 3)

	// A precommit under the proof of another one the node asked for: taken, it
	// would sit at that index, the true one would come too late, and the
	// commit would never hash to the header's.
	moved := *msgs[0]
	moved.Proof = msgs[1].Proof
	cs1.peerMsgQueue <- msgInfo{&moved, "some peer"}
	swapped := *msgs[0]
	swapped.Proof.Index = msgs[1].Proof.Index
	cs1.peerMsgQueue <- msgInfo{&swapped, "some peer"}

	for _, msg := range msgs {
		cs1.peerMsgQueue <- msgInfo{msg, "some peer"}
	}
	ensureNewRound(newRoundCh, 3, 0)
	drainEvents(t, newRoundCh)

	stored := cs1.blockStore.LoadBlock(2)
	require.NoError(t, stored.ValidateBasic())
	assert.Equal(t, next.commit.Hash(), stored.LastCommit.Hash())
	assert.Equal(t, next.commit.Hash(), cs1.blockStore.LoadBlockCommit(1).Hash())
	assert.NotEqual(t, next.commit.Hash(), cs1.blockStore.LoadSeenCommit(1).Hash())
}

// A node that fetched a precommit, then prevoted and locked on the block,
// comes back from a stop holding that block with its commit and its lock: the
// fetched precommit is in the WAL, and no peer has to send it again.
func TestStateReplaysFetchedLastCommitSig(t *testing.T) {
	t.Parallel()

	cs1, vss, restart := restartableCommitOutsideState(t, 4)
	newRoundCh := subscribe(cs1.evsw, cstypes.EventNewRound{})
	voteCh := subscribeToVoter(cs1, cs1.privValidator.PubKey().Address())

	startFrom(cs1, 1, 0)
	next := commitHeightOneWithout(t, cs1, vss, newRoundCh, voteCh, false)
	next.propose(t, cs1, vss[1])
	for _, msg := range next.serve(t, waitForWant(t, cs1, 1)) {
		cs1.peerMsgQueue <- msgInfo{msg, "some peer"}
	}
	ensurePrevote(voteCh, 2, 0)
	signAddVotes(cs1, types.PrevoteType, next.block.Hash(), next.parts.Header(), vss[1:]...)
	ensurePrecommit(voteCh, 2, 0)
	require.True(t, cs1.GetRoundState().LockedBlock.HashesTo(next.block.Hash()), "test setup: the node must lock on the block")
	drainEvents(t, newRoundCh, voteCh)
	cs1.Stop()
	cs1.Wait()

	cs2 := restart()
	require.NoError(t, cs2.Start())
	defer func() {
		cs2.Stop()
		cs2.Wait()
	}()

	rs := cs2.GetRoundState()
	require.Equal(t, int64(2), rs.Height)
	require.True(t, rs.ProposalBlock.HashesTo(next.block.Hash()), "the node came back without the block")
	require.Equal(t, next.commit.Hash(), rs.ProposalBlock.LastCommit.Hash())
	require.True(t, rs.LockedBlock.HashesTo(next.block.Hash()), "the node came back without its lock")
	require.Equal(t, 0, rs.LockedRound)
	_, _, want := cs2.lastCommitWant()
	require.Nil(t, want)
}

// The proposal parts can start over under the same header while the node
// waits for a precommit: a later round, or the commit step, makes a new part
// set of it. The precommit that arrives then is kept, the node asks for
// nothing until the parts are whole again, and then holds the block.
func TestStateKeepsLastCommitSigWhileProposalPartsStartOver(t *testing.T) {
	t.Parallel()

	cs1, vss := commitOutsideState(t, 4)
	newRoundCh := subscribe(cs1.evsw, cstypes.EventNewRound{})
	voteCh := subscribeToVoter(cs1, cs1.privValidator.PubKey().Address())

	startFrom(cs1, 1, 0)
	defer func() {
		cs1.Stop()
		cs1.Wait()
	}()

	next := commitHeightOneWithout(t, cs1, vss, newRoundCh, voteCh, false)
	next.propose(t, cs1, vss[1])
	msgs := next.serve(t, waitForWant(t, cs1, 1))

	cs1.mtx.Lock()
	cs1.ProposalBlockParts = types.NewPartSetFromHeader(next.parts.Header())
	cs1.mtx.Unlock()
	_, _, want := cs1.lastCommitWant()
	require.Nil(t, want, "the node asks for precommits of a block whose parts it does not hold")

	cs1.peerMsgQueue <- msgInfo{msgs[0], "some peer"}
	for i := range next.parts.Total() {
		require.NoError(t, cs1.AddProposalBlockPart(2, 0, next.parts.GetPart(i), "some peer"))
	}
	ensurePrevote(voteCh, 2, 0)
	validatePrevote(cs1, 0, vss[0], next.block.Hash())
	select {
	case <-cs1.done:
		t.Fatal("the consensus loop exited")
	default:
	}
	drainEvents(t, newRoundCh, voteCh)
}

// The precommits fetched for a commit stay for the height: decoding a block
// over another commit, and parts that are not the proposal's, neither drops
// them nor changes what the proposal block waits for.
func TestStateKeepsLastCommitFetchesAcrossBlocks(t *testing.T) {
	t.Parallel()

	cs1, vss := commitOutsideState(t, 4)
	newRoundCh := subscribe(cs1.evsw, cstypes.EventNewRound{})
	voteCh := subscribeToVoter(cs1, cs1.privValidator.PubKey().Address())

	startFrom(cs1, 1, 0)
	defer func() {
		cs1.Stop()
		cs1.Wait()
	}()

	next := commitHeightOneWithout(t, cs1, vss, newRoundCh, voteCh, false)
	// Another block for height 2, over the commit the node holds whole.
	state := cs1.GetState()
	_, otherParts := state.MakeBlock(2, []types.Tx{{0x01}}, cs1.blockStore.LoadSeenCommit(1), vss[1].PubKey().Address())
	decode := func(parts *types.PartSet) (*types.Block, error) {
		cs1.mtx.Lock()
		defer cs1.mtx.Unlock()
		return cs1.decodeBlockParts(parts, nil)
	}

	next.propose(t, cs1, vss[1])
	want := waitForWant(t, cs1, 1)

	// Parts that are not the proposal's decode, and the proposal still waits.
	block, err := decode(otherParts)
	require.NoError(t, err)
	require.NotNil(t, block.LastCommit)
	require.True(t, waitForWant(t, cs1, 1).GetIndex(3), "decoding other parts changed what the proposal block waits for")

	for _, msg := range next.serve(t, want) {
		cs1.peerMsgQueue <- msgInfo{msg, "some peer"}
	}
	ensurePrevote(voteCh, 2, 0)

	// The other block becomes the proposal, then the first one again: its
	// commit is still whole.
	cs1.mtx.Lock()
	cs1.ProposalBlock, cs1.ProposalBlockParts = nil, otherParts
	cs1.mtx.Unlock()
	_, err = decode(otherParts)
	require.NoError(t, err)
	cs1.mtx.Lock()
	cs1.ProposalBlockParts = next.parts
	cs1.mtx.Unlock()
	block, err = decode(next.parts)
	require.NoError(t, err, "the node fetches again a commit it had whole")
	require.Equal(t, next.commit.Hash(), block.LastCommit.Hash())
	drainEvents(t, newRoundCh, voteCh)
}

// A precommit that answers the request for an earlier proposal's commit is
// kept when another block has become the proposal, and parts whose decode
// fails start no fetch.
func TestStateKeepsLastCommitSigOfEarlierProposal(t *testing.T) {
	t.Parallel()

	cs1, vss := commitOutsideState(t, 4)
	newRoundCh := subscribe(cs1.evsw, cstypes.EventNewRound{})
	voteCh := subscribeToVoter(cs1, cs1.privValidator.PubKey().Address())

	startFrom(cs1, 1, 0)
	defer func() {
		cs1.Stop()
		cs1.Wait()
	}()

	next := commitHeightOneWithout(t, cs1, vss, newRoundCh, voteCh, false)
	drainEvents(t, newRoundCh, voteCh)

	// Another block for height 2, over another commit the node lacks the
	// fourth precommit of: the proposer's without the second.
	otherSigs := append([]*types.CommitSig(nil), next.commit.Precommits...)
	otherSigs[1] = nil
	state := cs1.GetState()
	other, otherParts := state.MakeBlock(2, nil, types.NewCommit(next.commit.BlockID, otherSigs), vss[1].PubKey().Address())
	require.NotEqual(t, next.block.LastCommitHash, other.LastCommitHash)

	next.propose(t, cs1, vss[1])
	msgs := next.serve(t, waitForWant(t, cs1, 1))

	decode := func(parts *types.PartSet) (*types.Block, error) {
		cs1.mtx.Lock()
		defer cs1.mtx.Unlock()
		cs1.ProposalBlock, cs1.ProposalBlockParts = nil, parts
		return cs1.decodeBlockParts(parts, nil)
	}
	_, err := decode(otherParts)
	require.ErrorIs(t, err, errLastCommitPending)
	_, hash, _ := cs1.lastCommitWant()
	require.Equal(t, other.LastCommitHash, hash)

	// The answer to the first request arrives now.
	cs1.mtx.Lock()
	require.NoError(t, cs1.addLastCommitSig(msgs[0]))
	cs1.mtx.Unlock()
	block, err := decode(next.parts)
	require.NoError(t, err, "the node dropped a precommit of a commit it collects")
	require.Equal(t, next.commit.Hash(), block.LastCommit.Hash())

	// Parts of a block with a ref and a field past its end are a failed
	// decode, not a block waiting for its commit.
	raw := amino.MustMarshal(mustDecodeBlock(t, otherParts))
	raw = append(raw, 0x2a, 0x00)
	garbage := types.NewPartSetFromData(append(binary.AppendUvarint(nil, uint64(len(raw))), raw...), types.BlockPartSizeBytes)
	_, err = decode(garbage)
	require.Error(t, err)
	require.NotErrorIs(t, err, errLastCommitPending)
}

// mustDecodeBlock decodes the block parts carry, without its commit.
func mustDecodeBlock(t *testing.T, parts *types.PartSet) *types.Block {
	t.Helper()

	block := new(types.Block)
	_, err := amino.UnmarshalSizedReader(parts.GetReader(), block, 0)
	require.NoError(t, err)
	return block
}

// A peer is served the latest request it made, at once, but no more precommits
// per window than one commit holds, and only for the block it works on.
func TestPeerStateServesLastCommitWithinBudget(t *testing.T) {
	t.Parallel()

	commit := types.NewCommit(types.BlockID{Hash: make([]byte, 32)}, []*types.CommitSig{
		{Type: types.PrecommitType, Height: 1, ValidatorIndex: 0},
		{Type: types.PrecommitType, Height: 1, ValidatorIndex: 1},
		{Type: types.PrecommitType, Height: 1, ValidatorIndex: 2},
	})
	loads := 0
	load := func(int64, []byte) *types.Commit {
		loads++
		return commit
	}
	request := func(height int64) *LastCommitRequestMessage {
		return &LastCommitRequestMessage{Height: height, LastCommitHash: commit.Hash(), Want: fullBitArray(3)}
	}
	var (
		start    = time.Now()
		interval = time.Second
		ps       = NewPeerState(nil)
	)
	ps.PRS.Height = 2

	// A request replaces the one before it without waiting.
	first := request(2)
	ps.setLastCommitRequest(first)
	msg, served := ps.nextLastCommitSig(start, interval, load)
	require.Equal(t, 0, msg.Proof.Index)
	second := request(2)
	ps.setLastCommitRequest(second)
	// The send of the first request's precommit ends only now: it does not
	// count against the second.
	ps.sentLastCommitSig(served)
	for want := range 3 {
		msg, served = ps.nextLastCommitSig(start, interval, load)
		require.NotNil(t, msg, "precommit %d", want)
		require.Same(t, second, served)
		require.Equal(t, want, msg.Proof.Index)
		require.NoError(t, msg.Proof.Verify(commit.Hash(), msg.Sig.HashLeaf()))
		ps.sentLastCommitSig(served)
	}

	// Three precommits went out in this window: a third request waits for the
	// next, and is not loaded before.
	loads = 0
	ps.setLastCommitRequest(request(2))
	msg, _ = ps.nextLastCommitSig(start.Add(interval-1), interval, load)
	require.Nil(t, msg)
	require.Zero(t, loads)
	msg, _ = ps.nextLastCommitSig(start.Add(interval), interval, load)
	require.NotNil(t, msg)

	// A request for a block the peer does not work on is dropped unloaded.
	for _, height := range []int64{1, 4} {
		loads = 0
		ps.setLastCommitRequest(request(height))
		msg, _ = ps.nextLastCommitSig(start.Add(3*interval), interval, load)
		require.Nil(t, msg, "height %d", height)
		require.Zero(t, loads, "height %d", height)
	}
	ps.setLastCommitRequest(request(3))
	msg, _ = ps.nextLastCommitSig(start.Add(5*interval), interval, load)
	require.NotNil(t, msg, "the peer's step message may still be on the way")
}

// A ref that names fewer signers than the commit Header.LastCommitHash hashes
// is refused once every precommit it names is proven, and asked for no more.
func TestStateRefusesLastCommitRefOverOtherCommit(t *testing.T) {
	t.Parallel()

	cs1, vss := commitOutsideState(t, 4)
	newRoundCh := subscribe(cs1.evsw, cstypes.EventNewRound{})
	voteCh := subscribeToVoter(cs1, cs1.privValidator.PubKey().Address())

	startFrom(cs1, 1, 0)
	defer func() {
		cs1.Stop()
		cs1.Wait()
	}()

	next := commitHeightOneWithout(t, cs1, vss, newRoundCh, voteCh, false)

	// The proposer hashes the commit of four precommits and names three
	// signers, the ones whose precommits the node holds.
	named := types.NewCommit(next.commit.BlockID, append([]*types.CommitSig(nil), next.commit.Precommits...))
	named.Precommits[3] = nil
	next.block.LastCommitRef = types.NewCommitRef(named)
	next.parts = next.block.MakePartSet(types.BlockPartSizeBytes)
	next.propose(t, cs1, vss[1])

	// The node's own three do not hash to the header's, so it asks for them.
	want := waitForWant(t, cs1, 3)
	require.False(t, want.GetIndex(3))
	msgs := next.serve(t, want)
	require.Len(t, msgs, 3)
	for _, msg := range msgs {
		cs1.peerMsgQueue <- msgInfo{msg, "some peer"}
	}

	require.Eventually(t, func() bool {
		_, _, want := cs1.lastCommitWant()
		return want == nil
	}, 10*time.Second, 5*time.Millisecond, "the node keeps asking for a commit no peer can serve")
	ensureNoNewEvent(voteCh, 200*time.Millisecond, "the node voted on a block whose ref names another commit")
	require.Nil(t, cs1.GetRoundState().ProposalBlock)
	drainEvents(t, newRoundCh, voteCh)
}

// sentMessages records what a reactor sends a mock peer.
type sentMessages struct {
	mtx  sync.Mutex
	msgs []ConsensusMessage
}

func (sent *sentMessages) send(_ byte, bz []byte) bool {
	msg, err := decodeMsg(bz)
	if err != nil {
		panic(err)
	}
	sent.mtx.Lock()
	defer sent.mtx.Unlock()
	sent.msgs = append(sent.msgs, msg)
	return true
}

// lastCommitRequests returns the requests sent so far.
func (sent *sentMessages) lastCommitRequests() (requests []*LastCommitRequestMessage) {
	sent.mtx.Lock()
	defer sent.mtx.Unlock()
	for _, msg := range sent.msgs {
		if request, ok := msg.(*LastCommitRequestMessage); ok {
			requests = append(requests, request)
		}
	}
	return requests
}

// takeLastCommitSigs returns the precommits sent so far, and forgets them.
func (sent *sentMessages) takeLastCommitSigs() (sigs []*LastCommitSigMessage) {
	sent.mtx.Lock()
	defer sent.mtx.Unlock()
	kept := sent.msgs[:0]
	for _, msg := range sent.msgs {
		if sig, ok := msg.(*LastCommitSigMessage); ok {
			sigs = append(sigs, sig)
		} else {
			kept = append(kept, msg)
		}
	}
	sent.msgs = kept
	return sigs
}

// mockConsensusPeer returns a started peer that records what it is sent.
func mockConsensusPeer(t *testing.T) (*p2pmock.Peer, *sentMessages) {
	t.Helper()

	var (
		peer = p2pmock.GeneratePeers(t, 1)[0]
		sent = new(sentMessages)
		kv   sync.Map
	)
	peer.SendFn, peer.TrySendFn = sent.send, sent.send
	peer.SetFn = func(key string, value any) { kv.Store(key, value) }
	peer.GetFn = func(key string) any {
		value, _ := kv.Load(key)
		return value
	}
	require.NoError(t, peer.Start())
	t.Cleanup(func() { peer.Stop() })
	return peer, sent
}

// Over the reactor: a node that lacks a precommit asks a peer at its height
// for it and takes the answer, and serves a peer's request both for its
// proposal block and for a block in its store.
func TestReactorAsksForAndServesLastCommitSigs(t *testing.T) {
	t.Parallel()

	cs1, vss := commitOutsideState(t, 4)
	newRoundCh := subscribe(cs1.evsw, cstypes.EventNewRound{})
	voteCh := subscribeToVoter(cs1, cs1.privValidator.PubKey().Address())

	css := []*ConsensusState{cs1}
	reactors, blocksSubs, eventSwitches, p2pSwitches := startConsensusNet(t, css, 1)
	defer stopConsensusNet(log.NewTestingLogger(t), reactors, eventSwitches, p2pSwitches)
	defer func() {
		cs1.Stop()
		cs1.Wait()
	}()
	drainEvents(t, blocksSubs...)
	reactor := reactors[0]

	peer, sent := mockConsensusPeer(t)
	reactor.InitPeer(peer)
	reactor.AddPeer(peer)
	receive := func(chID byte, msg ConsensusMessage) {
		reactor.Receive(chID, peer, amino.MustMarshalAny(msg))
	}

	next := commitHeightOneWithout(t, cs1, vss, newRoundCh, voteCh, false)
	receive(StateChannel, &NewRoundStepMessage{Height: 2, Round: 0, Step: cstypes.RoundStepPropose, LastCommitRound: 0})
	next.propose(t, cs1, vss[1])

	// The node asks the peer for the precommit it lacks.
	var request *LastCommitRequestMessage
	require.Eventually(t, func() bool {
		if requests := sent.lastCommitRequests(); len(requests) > 0 {
			request = requests[0]
		}
		return request != nil
	}, 10*time.Second, 5*time.Millisecond, "the node asked the peer for nothing")
	require.Equal(t, int64(2), request.Height)
	require.Equal(t, next.block.LastCommitHash, request.LastCommitHash)
	require.Equal(t, 1, countBits(request.Want))
	require.True(t, request.Want.GetIndex(3))

	answer := next.serve(t, request.Want)

	// A peer the node asked nothing sends the precommit: it does not reach
	// the consensus queue. Nor is a peer whose send queue is full counted as
	// asked.
	stranger, _ := mockConsensusPeer(t)
	reactor.InitPeer(stranger)
	reactor.Receive(DataChannel, stranger, amino.MustMarshalAny(answer[0]))
	deaf, _ := mockConsensusPeer(t)
	deaf.SendFn = func(byte, []byte) bool { return false }
	reactor.InitPeer(deaf)
	reactor.AddPeer(deaf)
	reactor.Receive(StateChannel, deaf, amino.MustMarshalAny(&NewRoundStepMessage{Height: 2, Round: 0, Step: cstypes.RoundStepPropose, LastCommitRound: 0}))
	ensureNoNewEvent(voteCh, 200*time.Millisecond, "the node took a precommit from a peer it asked nothing")
	deafState := deaf.Get(types.PeerStateKey).(*PeerState)
	require.True(t, deafState.lastCommitAskDue(next.block.LastCommitHash, time.Now(), time.Hour),
		"a request that was not sent counts as sent")

	// The peer answers, and the node prevotes the block. It takes from the
	// peer as many precommits as it asked for, and no more.
	for _, msg := range answer {
		receive(DataChannel, msg)
	}
	peerState := peer.Get(types.PeerStateKey).(*PeerState)
	require.False(t, peerState.takeLastCommitSig(answer[0]))
	ensurePrevote(voteCh, 2, 0)
	validatePrevote(cs1, 0, vss[0], next.block.Hash())

	// The peer asks for the whole commit of the node's proposal block.
	serves := func() []*LastCommitSigMessage {
		t.Helper()

		// A peer is served one request per lastCommitServeGossips.
		time.Sleep(2 * lastCommitServeGossips * cs1.config.PeerGossipSleepDuration)
		receive(DataChannel, &LastCommitRequestMessage{Height: 2, LastCommitHash: next.block.LastCommitHash, Want: fullBitArray(4)})
		var sigs []*LastCommitSigMessage
		require.Eventually(t, func() bool {
			sigs = append(sigs, sent.takeLastCommitSigs()...)
			return len(sigs) >= 4
		}, 10*time.Second, 5*time.Millisecond, "the node did not serve the commit")
		require.Len(t, sigs, 4)
		seen := map[int]bool{}
		for _, sig := range sigs {
			require.NoError(t, sig.Proof.Verify(next.block.LastCommitHash, sig.Sig.HashLeaf()))
			require.Equal(t, 4, sig.Proof.Total)
			seen[sig.Proof.Index] = true
		}
		require.Len(t, seen, 4)
		return sigs
	}
	serves()

	// And again once the block is in the node's store.
	signAddVotes(cs1, types.PrevoteType, next.block.Hash(), next.parts.Header(), vss[1:]...)
	ensurePrecommit(voteCh, 2, 0)
	signAddVotes(cs1, types.PrecommitType, next.block.Hash(), next.parts.Header(), vss[1:]...)
	ensureNewRound(newRoundCh, 3, 0)
	drainEvents(t, newRoundCh, voteCh)
	serves()

	// A request for a commit the node does not hold is dropped.
	time.Sleep(2 * lastCommitServeGossips * cs1.config.PeerGossipSleepDuration)
	other := bitarray.NewBitArray(4)
	other.SetIndex(0, true)
	receive(DataChannel, &LastCommitRequestMessage{Height: 2, LastCommitHash: bytes.Repeat([]byte{1}, 32), Want: other})
	time.Sleep(10 * cs1.config.PeerGossipSleepDuration)
	require.Empty(t, sent.takeLastCommitSigs())
}

// A network of validators on a chain with Block.CommitOutsideBody makes
// blocks: every block has a ref and its commit, and every node stores the
// same commit for each height, the one the next block's header hashes.
func TestReactorCommitOutsideBody(t *testing.T) {
	t.Parallel()

	const (
		N       = 4
		heights = 8
	)
	genDoc, privVals := commitOutsideGenesis(N)
	css, cleanup := consensusNetFromGenesis(genDoc, privVals, "consensus_commit_outside_test", newMockTickerFunc(true), newCounter)
	defer cleanup()
	reactors, blocksSubs, eventSwitches, p2pSwitches := startConsensusNet(t, css, N)
	defer stopConsensusNet(log.NewTestingLogger(t), reactors, eventSwitches, p2pSwitches)

	for range heights {
		timeoutWaitGroup(t, N, func(j int) {
			block := (<-blocksSubs[j]).(types.EventNewBlock).Block
			assert.NotNil(t, block.LastCommitRef, "height %d", block.Height)
			assert.NoError(t, block.ValidateBasic(), "height %d", block.Height)
		}, css)
	}

	asked := 0
	for _, reactor := range reactors {
		reactor.lastCommitAsks.mtx.Lock()
		if !reactor.lastCommitAsks.ask.last.IsZero() {
			asked++
		}
		reactor.lastCommitAsks.mtx.Unlock()
	}
	t.Logf("%d of %d nodes asked a peer for precommits", asked, N)

	for height := int64(2); height <= heights; height++ {
		want := css[0].blockStore.LoadBlock(height)
		require.NotNil(t, want.LastCommitRef)
		for j, cs := range css {
			got := cs.blockStore.LoadBlock(height)
			require.NoError(t, got.ValidateBasic(), "node %d height %d", j, height)
			require.Equal(t, want.LastCommitHash, got.LastCommit.Hash(), "node %d height %d", j, height)
			require.Equal(t, want.LastCommitHash, cs.blockStore.LoadBlockCommit(height-1).Hash(), "node %d height %d", j, height)
			for i := range cs.blockStore.LoadBlockMeta(height).BlockID.PartsHeader.Total {
				for _, precommit := range got.LastCommit.Precommits {
					if precommit != nil {
						require.False(t, bytes.Contains(cs.blockStore.LoadBlockPart(height, i).Bytes, precommit.Signature))
					}
				}
			}
		}
	}
}

// A validator on a chain with Block.CommitOutsideBody crashes at each WAL
// write of three heights, and after each crash replays its WAL and makes
// blocks again: it puts the commit a block names back from its store.
func TestWALCrashCommitOutsideBody(t *testing.T) {
	t.Parallel()

	consensusReplayConfig, genesisFile := ResetConfig(t.Name())
	genDoc, err := types.GenesisDocFromFile(genesisFile)
	require.NoError(t, err)
	genDoc.ConsensusParams = types.DefaultConsensusParams()
	genDoc.ConsensusParams.Block.CommitOutsideBody = true
	require.NoError(t, genDoc.SaveAs(genesisFile))

	crashWALandCheckLiveness(t, consensusReplayConfig, genesisFile,
		func(_ dbm.DB, cs *ConsensusState, ctx context.Context) {
			require.True(t, cs.state.ConsensusParams.Block.CommitOutsideBody)
			go sendTxs(ctx, cs)
		}, 3)
}

func TestLastCommitRequestMessageValidateBasic(t *testing.T) {
	t.Parallel()

	valid := func() *LastCommitRequestMessage {
		want := bitarray.NewBitArray(4)
		want.SetIndex(1, true)
		return &LastCommitRequestMessage{Height: 2, LastCommitHash: bytes.Repeat([]byte{1}, 32), Want: want}
	}
	require.NoError(t, valid().ValidateBasic())

	for _, tc := range []struct {
		name   string
		change func(*LastCommitRequestMessage)
		want   string
	}{
		{"zero height", func(m *LastCommitRequestMessage) { m.Height = 0 }, "Non-positive Height"},
		{"short hash", func(m *LastCommitRequestMessage) { m.LastCommitHash = []byte{1} }, "wrong LastCommitHash size"},
		{"no want", func(m *LastCommitRequestMessage) { m.Want = nil }, "Empty Want"},
		{"want too big", func(m *LastCommitRequestMessage) { m.Want = bitarray.NewBitArray(types.MaxVotesCount + 1) }, "too big"},
		{"want elems short", func(m *LastCommitRequestMessage) { m.Want.Bits = 65 }, "wrong Want"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			msg := valid()
			tc.change(msg)
			require.ErrorContains(t, msg.ValidateBasic(), tc.want)
		})
	}
}

func TestLastCommitSigMessageValidateBasic(t *testing.T) {
	t.Parallel()

	valid := func() *LastCommitSigMessage {
		return &LastCommitSigMessage{
			Height:         2,
			LastCommitHash: make([]byte, 32),
			Sig:            &types.CommitSig{Type: types.PrecommitType},
			Proof:          merkle.SimpleProof{Total: 4, Index: 1, LeafHash: make([]byte, 32)},
		}
	}
	require.NoError(t, valid().ValidateBasic())

	for _, tc := range []struct {
		name   string
		change func(*LastCommitSigMessage)
		want   string
	}{
		{"zero height", func(m *LastCommitSigMessage) { m.Height = 0 }, "Non-positive Height"},
		{"short hash", func(m *LastCommitSigMessage) { m.LastCommitHash = []byte{1} }, "wrong LastCommitHash size"},
		{"no sig", func(m *LastCommitSigMessage) { m.Sig = nil }, "nil Sig"},
		{"short leaf hash", func(m *LastCommitSigMessage) { m.Proof.LeafHash = nil }, "wrong Proof"},
		{"negative index", func(m *LastCommitSigMessage) { m.Proof.Index = -1 }, "wrong Proof"},
		{"no total", func(m *LastCommitSigMessage) { m.Proof.Total = 0 }, "want 1 to"},
		{"total too big", func(m *LastCommitSigMessage) { m.Proof.Total = types.MaxVotesCount + 1 }, "want 1 to"},
		{"index past total", func(m *LastCommitSigMessage) { m.Proof.Index = 4 }, "out of range"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			msg := valid()
			tc.change(msg)
			require.ErrorContains(t, msg.ValidateBasic(), tc.want)
		})
	}
}
