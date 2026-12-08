package consensus

import (
	"bytes"
	"context"
	goerrors "errors"
	"fmt"
	"log/slog"
	"reflect"
	"runtime/debug"
	"sync"
	"time"

	"github.com/gnolang/gno/tm2/pkg/amino"
	cnscfg "github.com/gnolang/gno/tm2/pkg/bft/consensus/config"
	cstypes "github.com/gnolang/gno/tm2/pkg/bft/consensus/types"
	"github.com/gnolang/gno/tm2/pkg/bft/privval/signer/remote/client"
	sm "github.com/gnolang/gno/tm2/pkg/bft/state"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	tmtime "github.com/gnolang/gno/tm2/pkg/bft/types/time"
	walm "github.com/gnolang/gno/tm2/pkg/bft/wal"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/errors"
	"github.com/gnolang/gno/tm2/pkg/events"
	osm "github.com/gnolang/gno/tm2/pkg/os"
	p2pTypes "github.com/gnolang/gno/tm2/pkg/p2p/types"
	"github.com/gnolang/gno/tm2/pkg/service"
	"github.com/gnolang/gno/tm2/pkg/telemetry"
	"github.com/gnolang/gno/tm2/pkg/telemetry/metrics"
)

// -----------------------------------------------------------------------------
// Errors

var (
	ErrInvalidProposalSignature     = errors.New("Error invalid proposal signature")
	ErrInvalidProposalPOLRound      = errors.New("Error invalid proposal POL round")
	ErrInvalidProposalPartSetHeader = errors.New("Error invalid proposal part set header")
	ErrVoteHeightMismatch           = errors.New("Error vote height mismatch")
)

// -----------------------------------------------------------------------------
// Messages

var msgQueueSize = 1000

// WAL message.
type newRoundStepInfo struct {
	cstypes.HRS `json:"hrs"`
}

// WAL message.
// msgs from the reactor which may update the state
type msgInfo struct {
	Msg    ConsensusMessage `json:"msg"`
	PeerID p2pTypes.ID      `json:"peer_key"`
}

// WAL message.
// internally generated messages which may update the state
type timeoutInfo struct {
	Duration time.Duration         `json:"duration"`
	Height   int64                 `json:"height"`
	Round    int                   `json:"round"`
	Step     cstypes.RoundStepType `json:"step"`
}

func (ti *timeoutInfo) String() string {
	return fmt.Sprintf("%v ; %d/%d %v", ti.Duration, ti.Height, ti.Round, ti.Step)
}

func (ti *timeoutInfo) GetHRS() cstypes.HRS {
	if ti == nil {
		return cstypes.HRS{}
	} else {
		return cstypes.HRS{Height: ti.Height, Round: ti.Round, Step: ti.Step}
	}
}

// interface to the mempool
type txNotifier interface {
	TxsAvailable() <-chan struct{}
}

// interface to the evidence pool
type evidencePool interface {
	// ReportConflictingVotes reports conflicting votes to the evidence pool
	// to be processed into evidence.
	ReportConflictingVotes(voteA, voteB *types.Vote)
}

// NoOpEvidencePool is a no-op implementation of evidencePool.
// TODO: replace with a real evidence pool that persists double-signing
// evidence and enables validator slashing.
type NoOpEvidencePool struct{}

func (NoOpEvidencePool) ReportConflictingVotes(_, _ *types.Vote) {}

// ConsensusState handles execution of the consensus algorithm.
// It processes votes and proposals, and upon reaching agreement,
// commits blocks to the chain and executes them against the application.
// The internal state machine receives input from peers, the internal validator, and from a timer.
type ConsensusState struct {
	service.BaseService

	// config details
	config        *cnscfg.ConsensusConfig
	privValidator types.PrivValidator // for signing votes

	// store blocks and commits
	blockStore sm.BlockStore

	// create and execute blocks
	blockExec *sm.BlockExecutor

	// notify us if txs are available
	txNotifier txNotifier

	// add evidence to the pool when it's detected
	evpool evidencePool

	// internal state
	mtx sync.RWMutex
	cstypes.RoundState
	state sm.State // State until height-1.

	// droppedParts holds the height's last complete part set whose block
	// addProposalBlockPart refused, for a replayed precommit to lock on.
	droppedParts *types.PartSet

	// proposalCheck is ValidateBlock's result for proposalChecked, so that
	// prevote, voteTime, precommit and commit check a proposal block once.
	proposalChecked *types.Block
	proposalCheck   error

	// commitFetches collects, by Header.LastCommitHash, the LastCommit of the
	// blocks of this height that have a LastCommitRef, and commitFetch is the
	// one of the proposal block. See last_commit.go.
	commitFetches map[string]*lastCommitFetch
	commitFetch   *lastCommitFetch

	// state changes may be triggered by: msgs from peers,
	// msgs from ourself, or by timeouts
	peerMsgQueue     chan msgInfo
	internalMsgQueue chan msgInfo
	timeoutTicker    TimeoutTicker

	// information about about added votes and block parts are written on this channel
	// so statistics can be computed by reactor
	statsMsgQueue chan msgInfo

	// we use evsw to trigger event broadcasts in the reactor, and to notify
	// non-consensus subscribers, notably the file logger, which external
	// processes consume to serve e.g. websocket clients.
	evsw events.EventSwitch

	// a Write-Ahead Log ensures we can recover from any kind of crash
	// and helps us avoid signing conflicting votes
	wal          walm.WAL
	walDisabled  bool
	replayMode   bool // so we don't log signing errors during replay
	doWALCatchup bool // determines if we even try to do the catchup

	// for tests where we want to limit the number of transitions the state makes
	nSteps int

	// some functions can be overwritten for testing
	decideProposal func(height int64, round int)
	doPrevote      func(height int64, round int)
	setProposal    func(proposal *types.Proposal) error

	// closed when we finish shutting down
	done chan struct{}
}

// StateOption sets an optional parameter on the ConsensusState.
type StateOption func(*ConsensusState)

// NewConsensusState returns a new ConsensusState.
func NewConsensusState(
	config *cnscfg.ConsensusConfig,
	state sm.State,
	blockExec *sm.BlockExecutor,
	blockStore sm.BlockStore,
	txNotifier txNotifier,
	evpool evidencePool,
	options ...StateOption,
) *ConsensusState {
	cs := &ConsensusState{
		config:           config,
		blockExec:        blockExec,
		blockStore:       blockStore,
		txNotifier:       txNotifier,
		evpool:           evpool,
		peerMsgQueue:     make(chan msgInfo, msgQueueSize),
		internalMsgQueue: make(chan msgInfo, msgQueueSize),
		timeoutTicker:    NewTimeoutTicker(),
		statsMsgQueue:    make(chan msgInfo, msgQueueSize),
		done:             nil,
		doWALCatchup:     !config.WALDisabled, // no catchup if WAL is disabled
		evsw:             events.NewEventSwitch(),
		wal:              walm.NopWAL{},
		walDisabled:      config.WALDisabled,
	}
	// set function defaults (may be overwritten before calling Start)
	cs.decideProposal = cs.defaultDecideProposal
	cs.doPrevote = cs.defaultDoPrevote
	cs.setProposal = cs.defaultSetProposal

	cs.updateToState(state)

	// Don't call scheduleRound0 yet.
	// We do that upon Start().
	cs.reconstructLastCommit(state)
	cs.BaseService = *service.NewBaseService(nil, "ConsensusState", cs)
	for _, option := range options {
		option(cs)
	}
	return cs
}

// ----------------------------------------
// Public interface

// SetLogger implements Service.
func (cs *ConsensusState) SetLogger(l *slog.Logger) {
	cs.BaseService.Logger = l
	cs.timeoutTicker.SetLogger(l)
}

// SetEventSwitch sets event bus.
func (cs *ConsensusState) SetEventSwitch(evsw events.EventSwitch) {
	cs.evsw = evsw
	cs.blockExec.SetEventSwitch(evsw)
}

// String returns a string.
func (cs *ConsensusState) String() string {
	// better not to access shared variables
	return "ConsensusState" // (H:%v R:%v S:%v", cs.Height, cs.Round, cs.Step)
}

// GetConfig returns a copy of the chain state.
func (cs *ConsensusState) GetConfigDeepCopy() *cnscfg.ConsensusConfig {
	cs.mtx.RLock()
	defer cs.mtx.RUnlock()
	return amino.DeepCopy(cs.config).(*cnscfg.ConsensusConfig)
}

// GetState returns a copy of the chain state.
func (cs *ConsensusState) GetState() sm.State {
	cs.mtx.RLock()
	defer cs.mtx.RUnlock()
	return cs.state.Copy()
}

// GetLastHeight returns the last height committed.
// If there were no blocks, returns 0.
func (cs *ConsensusState) GetLastHeight() int64 {
	cs.mtx.RLock()
	defer cs.mtx.RUnlock()
	return cs.RoundState.Height - 1
}

// GetRoundState returns a shallow copy of the internal consensus state.
func (cs *ConsensusState) GetRoundState() *cstypes.RoundState {
	cs.mtx.RLock()
	rs := cs.RoundState // copy
	cs.mtx.RUnlock()
	return &rs
}

// GetRoundStateDeepCopy returns a deep copy of the internal consensus state.
func (cs *ConsensusState) GetRoundStateDeepCopy() *cstypes.RoundState {
	cs.mtx.RLock()
	defer cs.mtx.RUnlock()
	rs := amino.DeepCopy(cs.RoundState).(cstypes.RoundState)
	return &rs
}

// GetRoundStateSimple returns a simplified representation, RoundStateSimple.
func (cs *ConsensusState) GetRoundStateSimple() cstypes.RoundStateSimple {
	cs.mtx.RLock()
	defer cs.mtx.RUnlock()
	return cs.RoundState.RoundStateSimple()
}

func (cs *ConsensusState) GetHRS() cstypes.HRS {
	cs.mtx.RLock()
	defer cs.mtx.RUnlock()
	return cs.RoundState.GetHRS()
}

// GetValidators returns a copy of the current validators.
func (cs *ConsensusState) GetValidators() (int64, []*types.Validator) {
	cs.mtx.RLock()
	defer cs.mtx.RUnlock()
	return cs.state.LastBlockHeight, cs.state.Validators.Copy().Validators
}

// SetPrivValidator sets the private validator account for signing votes.
func (cs *ConsensusState) SetPrivValidator(priv types.PrivValidator) {
	cs.mtx.Lock()
	cs.privValidator = priv
	cs.mtx.Unlock()
}

// SetTimeoutTicker sets the local timer. It may be useful to overwrite for testing.
func (cs *ConsensusState) SetTimeoutTicker(timeoutTicker TimeoutTicker) {
	cs.mtx.Lock()
	cs.timeoutTicker = timeoutTicker
	cs.mtx.Unlock()
}

// LoadCommit loads the commit for a given height.
func (cs *ConsensusState) LoadCommit(height int64) *types.Commit {
	cs.mtx.RLock()
	defer cs.mtx.RUnlock()
	if height == cs.blockStore.Height() {
		return cs.blockStore.LoadSeenCommit(height)
	}
	return cs.blockStore.LoadBlockCommit(height)
}

// OnStart implements service.Service.
// It loads the latest state via the WAL, and starts the timeout and receive routines.
func (cs *ConsensusState) OnStart() error {
	cs.done = make(chan struct{})

	if err := cs.evsw.Start(); err != nil && !goerrors.Is(err, service.ErrAlreadyStarted) {
		return err
	}

	// we may set the WAL in testing before calling Start,
	// so only OpenWAL if its still the walm.NopWAL
	if _, ok := cs.wal.(walm.NopWAL); ok && !cs.walDisabled {
		walFile := cs.config.WalFile()
		wal, err := cs.OpenWAL(walFile)
		if err != nil {
			cs.Logger.Error("Error loading ConsensusState wal", "err", err.Error())
			return err
		}
		cs.wal = wal
	}

	// we need the timeoutRoutine for replay so
	// we don't block on the tick chan.
	// NOTE: we will get a build up of garbage go routines
	// firing on the tockChan until the receiveRoutine is started
	// to deal with them (by that point, at most one will be valid)
	if err := cs.timeoutTicker.Start(); err != nil {
		return err
	}

	// we may have lost some votes if the process crashed
	// reload from consensus log to catchup
	if cs.doWALCatchup {
		if err := cs.catchupReplay(cs.Height); err != nil {
			// don't try to recover from data corruption error
			if walm.IsDataCorruptionError(err) {
				cs.Logger.Error("Encountered corrupt WAL file", "err", err.Error())
				cs.Logger.Error("Please repair the WAL file before restarting")
				fmt.Println(`You can attempt to repair the WAL as follows:

----
WALFILE=~/.tendermint/data/cs.wal/wal
cp $WALFILE ${WALFILE}.bak # backup the file
go run scripts/wal2json/main.go $WALFILE > wal.json # this will panic, but can be ignored
rm $WALFILE # remove the corrupt file
go run scripts/json2wal/main.go wal.json $WALFILE # rebuild the file without corruption
----`)

				return err
			}

			cs.Logger.Error("Error on catchup replay. Proceeding to start ConsensusState anyway", "err", err.Error())
			// NOTE: if we ever do return an error here,
			// make sure to stop the timeoutTicker
		}
	}

	// now start the receiveRoutine
	go cs.receiveRoutine(0)

	// schedule the first round!
	// use GetRoundState so we don't race the receiveRoutine for access
	cs.scheduleRound0(cs.GetRoundState())

	return nil
}

// Useful for testing.
func (cs *ConsensusState) StartWithoutWALCatchup() {
	cs.doWALCatchup = false // TODO not safe.
	cs.Start()
}

// OnStop implements service.Service.
func (cs *ConsensusState) OnStop() {
	cs.evsw.Stop()
	cs.timeoutTicker.Stop()
	// WAL is stopped in receiveRoutine.
}

// Wait waits for the the main routine to return.
// NOTE: be sure to Stop() the event switch and drain
// any event listeners or this may deadlock
func (cs *ConsensusState) Wait() {
	if cs.done != nil {
		<-cs.done
	}
}

// OpenWAL opens a file to log all consensus messages and timeouts for deterministic accountability
func (cs *ConsensusState) OpenWAL(walFile string) (walm.WAL, error) {
	wal, err := walm.NewWAL(walFile, maxMsgSize)
	if err != nil {
		cs.Logger.Error("Failed to open WAL for consensus state", "wal", walFile, "err", err)
		return nil, err
	}
	wal.SetLogger(cs.Logger.With("wal", walFile))
	if err := wal.Start(); err != nil {
		return nil, err
	}
	return wal, nil
}

// ------------------------------------------------------------
// Public interface for passing messages into the consensus state, possibly causing a state transition.
// If peerID == "", the msg is considered internal.
// Messages are added to the appropriate queue (peer or internal).
// If the queue is full, the function may block.
// TODO: should these return anything or let callers just use events?

// AddVote inputs a vote.
func (cs *ConsensusState) AddVote(vote *types.Vote, peerID p2pTypes.ID) (added bool, err error) {
	if peerID == "" {
		cs.internalMsgQueue <- msgInfo{&VoteMessage{vote}, ""}
	} else {
		cs.peerMsgQueue <- msgInfo{&VoteMessage{vote}, peerID}
	}

	// TODO: wait for event?!
	return false, nil
}

// SetProposal inputs a proposal.
func (cs *ConsensusState) SetProposal(proposal *types.Proposal, peerID p2pTypes.ID) error {
	if peerID == "" {
		cs.internalMsgQueue <- msgInfo{&ProposalMessage{proposal}, ""}
	} else {
		cs.peerMsgQueue <- msgInfo{&ProposalMessage{proposal}, peerID}
	}

	// TODO: wait for event?!
	return nil
}

// AddProposalBlockPart inputs a part of the proposal block.
func (cs *ConsensusState) AddProposalBlockPart(height int64, round int, part *types.Part, peerID p2pTypes.ID) error {
	if peerID == "" {
		cs.internalMsgQueue <- msgInfo{&BlockPartMessage{height, round, part}, ""}
	} else {
		cs.peerMsgQueue <- msgInfo{&BlockPartMessage{height, round, part}, peerID}
	}

	// TODO: wait for event?!
	return nil
}

// SetProposalAndBlock inputs the proposal and all block parts.
func (cs *ConsensusState) SetProposalAndBlock(proposal *types.Proposal, block *types.Block, parts *types.PartSet, peerID p2pTypes.ID) error {
	if err := cs.SetProposal(proposal, peerID); err != nil {
		return err
	}
	for i := range parts.Total() {
		part := parts.GetPart(i)
		if err := cs.AddProposalBlockPart(proposal.Height, proposal.Round, part, peerID); err != nil {
			return err
		}
	}
	return nil
}

// ------------------------------------------------------------
// internal functions for managing the state

func (cs *ConsensusState) updateHeight(height int64) {
	cs.Height = height
}

func (cs *ConsensusState) updateRoundStep(round int, step cstypes.RoundStepType) {
	cs.Round = round
	cs.Step = step
}

// enterNewRound(height, 0) at cs.StartTime.
func (cs *ConsensusState) scheduleRound0(rs *cstypes.RoundState) {
	// cs.Logger.Info("scheduleRound0", "now", tmtime.Now(), "startTime", cs.StartTime)
	sleepDuration := rs.StartTime.Sub(tmtime.Now())
	cs.scheduleTimeout(sleepDuration, rs.Height, 0, cstypes.RoundStepNewHeight)
}

// Attempt to schedule a timeout (by sending timeoutInfo on the tickChan)
func (cs *ConsensusState) scheduleTimeout(duration time.Duration, height int64, round int, step cstypes.RoundStepType) {
	cs.timeoutTicker.ScheduleTimeout(timeoutInfo{duration, height, round, step})
}

// send a msg into the receiveRoutine regarding our own proposal, block part, or vote
func (cs *ConsensusState) sendInternalMessage(mi msgInfo) {
	select {
	case cs.internalMsgQueue <- mi:
	default:
		// NOTE: using the go-routine means our votes can
		// be processed out of order.
		// TODO: use CList here for strict determinism and
		// attempt push to internalMsgQueue in receiveRoutine
		cs.Logger.Warn("Internal msg queue is full. Using a go-routine")
		go func() { cs.internalMsgQueue <- mi }()
	}
}

// Reconstruct LastCommit from SeenCommit, which we saved along with the block,
// (which happens even before saving the state)
func (cs *ConsensusState) reconstructLastCommit(state sm.State) {
	// Defensive guard: a state with LastBlockHeight strictly less than
	// InitialHeight-1 indicates a plumbing bug (handshaker should have set
	// LastBlockHeight = InitialHeight-1 on a fresh hardfork chain).
	if state.LastBlockHeight < state.InitialHeight-1 {
		panic(fmt.Sprintf("reconstructLastCommit: state.LastBlockHeight %d < state.InitialHeight-1 %d", state.LastBlockHeight, state.InitialHeight-1))
	}
	// Pre-genesis: no real block has been committed yet. Covers both standard
	// chain (LastBlockHeight==0, InitialHeight==1) and hardfork chain
	// (LastBlockHeight==InitialHeight-1) before the first block is produced.
	if state.LastBlockHeight < state.InitialHeight {
		return
	}
	seenCommit := cs.blockStore.LoadSeenCommit(state.LastBlockHeight)
	if seenCommit == nil {
		panic(fmt.Sprintf("Failed to reconstruct LastCommit: SeenCommit not found for height %d", state.LastBlockHeight))
	}
	lastPrecommits := types.CommitToVoteSet(state.ChainID, seenCommit, state.LastValidators)
	if !lastPrecommits.HasTwoThirdsMajority() {
		panic("Failed to reconstruct LastCommit: Does not have +2/3 maj")
	}
	cs.LastCommit = lastPrecommits
}

// Updates ConsensusState and increments height to match that of state.
// The round becomes 0 and cs.Step becomes cstypes.RoundStepNewHeight.
func (cs *ConsensusState) updateToState(state sm.State) {
	if cs.CommitRound > -1 && 0 < cs.Height && cs.Height != state.LastBlockHeight {
		panic(fmt.Sprintf("updateToState() expected state height of %v but found %v",
			cs.Height, state.LastBlockHeight))
	}
	if !cs.state.IsEmpty() && cs.state.LastBlockHeight+1 != cs.Height {
		// This might happen when someone else is mutating cs.state.
		// Someone forgot to pass in state.Copy() somewhere?!
		panic(fmt.Sprintf("Inconsistent cs.state.LastBlockHeight+1 %v vs cs.Height %v",
			cs.state.LastBlockHeight+1, cs.Height))
	}

	// If state isn't further out than cs.state, just ignore.
	// This happens when SwitchToConsensus() is called in the reactor.
	// We don't want to reset e.g. the Votes, but we still want to
	// signal the new round step, because other services (eg. txNotifier)
	// depend on having an up-to-date peer state!
	if !cs.state.IsEmpty() && (state.LastBlockHeight <= cs.state.LastBlockHeight) {
		cs.Logger.Debug("Ignoring updateToState()", "newHeight", state.LastBlockHeight+1, "oldHeight", cs.state.LastBlockHeight+1)
		cs.newStep()
		return
	}

	// Reset fields based on state.
	validators := state.Validators
	lastPrecommits := (*types.VoteSet)(nil)
	if cs.CommitRound > -1 && cs.Votes != nil {
		if !cs.Votes.Precommits(cs.CommitRound).HasTwoThirdsMajority() {
			panic("updateToState(state) called but last Precommit round didn't have +2/3")
		}
		lastPrecommits = cs.Votes.Precommits(cs.CommitRound)
	}

	// Next desired block height
	height := state.LastBlockHeight + 1

	// RoundState fields
	cs.updateHeight(height)
	cs.updateRoundStep(0, cstypes.RoundStepNewHeight)
	if cs.CommitTime.IsZero() {
		// "Now" makes it easier to sync up dev nodes.
		// We add timeoutCommit to allow transactions
		// to be gathered for the first block.
		// And alternative solution that relies on clocks:
		// cs.StartTime = state.LastBlockTime.Add(timeoutCommit)
		cs.StartTime = cs.config.Commit(tmtime.Now())
	} else {
		cs.StartTime = cs.config.Commit(cs.CommitTime)
	}

	cs.Validators = validators
	cs.Proposal = nil
	cs.ProposalBlock = nil
	cs.ProposalBlockParts = nil
	cs.LockedRound = -1
	cs.LockedBlock = nil
	cs.LockedBlockParts = nil
	cs.droppedParts = nil
	cs.proposalChecked = nil
	cs.proposalCheck = nil
	cs.commitFetches = nil
	cs.commitFetch = nil
	cs.ValidRound = -1
	cs.ValidBlock = nil
	cs.ValidBlockParts = nil
	cs.Votes = cstypes.NewHeightVoteSet(state.ChainID, height, validators)
	cs.CommitRound = -1
	cs.LastCommit = lastPrecommits
	cs.LastValidators = state.LastValidators
	cs.TriggeredTimeoutPrecommit = false

	cs.state = state

	// Finally, broadcast RoundState
	cs.newStep()
}

func (cs *ConsensusState) newStep() {
	nrsInfo := newRoundStepInfo{HRS: cs.RoundState.GetHRS()}
	cs.wal.Write(nrsInfo)
	cs.nSteps++
	// newStep is called by updateToState in NewConsensusState before the event switch is set!
	if cs.evsw != nil {
		cs.evsw.FireEvent(cs.EventNewRoundStep())
	}
}

// -----------------------------------------
// the main go routines

// receiveRoutine handles messages which may cause state transitions.
// it's argument (n) is the number of messages to process before exiting - use 0 to run forever
// It keeps the RoundState and is the only thing that updates it.
// Updates (state transitions) happen on timeouts, complete proposals, and 2/3 majorities.
// ConsensusState must be locked before any internal state is updated.
func (cs *ConsensusState) receiveRoutine(maxSteps int) {
	onExit := func() {
		// NOTE: the internalMsgQueue may have signed messages from our
		// priv_val that haven't hit the WAL, but its ok because
		// priv_val tracks LastSig

		// close wal now that we're done writing to it
		cs.wal.Stop()
		cs.wal.Wait()

		close(cs.done)
	}

	defer func() {
		if r := recover(); r != nil {
			// Log the panic if it's not due to the remote signer client being closed.
			if err, ok := r.(error); !ok || !goerrors.Is(err, client.ErrClientAlreadyClosed) {
				cs.Logger.Error("CONSENSUS FAILURE!!!", "err", r, "stack", string(debug.Stack()))
				// stop gracefully
				//
				// NOTE: We most probably shouldn't be running any further when there is
				// some unexpected panic. Some unknown error happened, and so we don't
				// know if that will result in the validator signing an invalid thing. It
				// might be worthwhile to explore a mechanism for manual resuming via
				// some console or secure RPC system, but for now, halting the chain upon
				// unexpected consensus bugs sounds like the better option.
			}
		}
		onExit()
	}()

	for {
		if maxSteps > 0 {
			panic("maxSteps not supported") // XXX
		}
		var mi msgInfo

		select {
		case <-cs.txNotifier.TxsAvailable():
			cs.handleTxsAvailable()
		case mi = <-cs.peerMsgQueue:
			cs.wal.Write(mi)
			// handles proposals, block parts, votes
			// may generate internal events (votes, complete proposals, 2/3 majorities)
			cs.handleMsg(mi)
		case mi = <-cs.internalMsgQueue:
			// handles proposals, block parts, votes
			cs.handleInternalMsg(mi)
		case ti := <-cs.timeoutTicker.Chan(): // tockChan:
			// The select above picks at random, so a proposer would otherwise
			// time out on the proposal it just signed.
			cs.handleQueuedInternalMsgs()
			cs.wal.Write(ti)
			// if the timeout is relevant to the rs
			// go to the next step
			cs.handleTimeout(ti, cs.RoundState)
		case <-cs.Quit():
			return
		}
	}
}

func (cs *ConsensusState) handleInternalMsg(mi msgInfo) {
	err := cs.wal.WriteSync(mi) // NOTE: fsync
	if err != nil {
		panic(fmt.Sprintf("Failed to write %v msg to consensus wal due to %v. Check your FS and restart the node", mi, err))
	}

	cs.handleMsg(mi)
}

// Handling one message can queue the next, so this takes only what the queue
// held when the tick was read. Nothing else reads it, so no receive blocks.
func (cs *ConsensusState) handleQueuedInternalMsgs() {
	for queued := len(cs.internalMsgQueue); queued > 0; queued-- {
		cs.handleInternalMsg(<-cs.internalMsgQueue)
	}
}

// state transitions on complete-proposal, 2/3-any, 2/3-one
func (cs *ConsensusState) handleMsg(mi msgInfo) {
	cs.mtx.Lock()
	defer cs.mtx.Unlock()

	var (
		added bool
		err   error
	)
	msg, peerID := mi.Msg, mi.PeerID
	switch msg := msg.(type) {
	case *ProposalMessage:
		// will not cause transition.
		// once proposal is set, we can receive block parts
		err = cs.setProposal(msg.Proposal)
	case *BlockPartMessage:
		// if the proposal is complete, we'll enterPrevote or tryFinalizeCommit
		added, err = cs.addProposalBlockPart(msg, peerID)
		if added {
			cs.statsMsgQueue <- mi
		}

		if err != nil && msg.Round != cs.Round {
			cs.Logger.Debug("Received block part from wrong round", "height", cs.Height, "csRound", cs.Round, "blockRound", msg.Round)
			err = nil
		}
	case *LastCommitSigMessage:
		// if it completes the proposal block, we'll enterPrevote or tryFinalizeCommit
		err = cs.addLastCommitSig(msg)
	case *VoteMessage:
		// attempt to add the vote and dupeout the validator if its a duplicate signature
		// if the vote gives us a 2/3-any or 2/3-one, we transition
		added = cs.tryAddVote(msg.Vote, peerID)
		if added {
			cs.statsMsgQueue <- mi
		}

		// NOTE: the vote is broadcast to peers by the reactor listening
		// for vote events

		// TODO: If rs.Height == vote.Height && rs.Round < vote.Round,
		// the peer is sending us CatchupCommit precommits.
		// We could make note of this and help filter in broadcastHasVoteMessage().
	default:
		cs.Logger.Error("Unknown msg type", "type", reflect.TypeOf(msg))
		return
	}

	if err != nil {
		cs.Logger.Error("Error with msg", "height", cs.Height, "round", cs.Round,
			"peer", peerID, "type", reflect.TypeOf(msg), "err", err)
	}
}

func (cs *ConsensusState) handleTimeout(ti timeoutInfo, rs cstypes.RoundState) {
	cs.Logger.Debug("Received tock", "timeout", ti.Duration, "height", ti.Height, "round", ti.Round, "step", ti.Step)

	// timeouts must be for current height, round, step
	if ti.Height != rs.Height || ti.Round < rs.Round || (ti.Round == rs.Round && ti.Step < rs.Step) {
		cs.Logger.Debug("Ignoring tock because we're ahead", "height", rs.Height, "round", rs.Round, "step", rs.Step)
		return
	}

	// the timeout will now cause a state transition
	cs.mtx.Lock()
	defer cs.mtx.Unlock()

	switch ti.Step {
	case cstypes.RoundStepNewHeight:
		// NewRound event fired from enterNewRound.
		// XXX: should we fire timeout here (for timeout commit)?
		cs.enterNewRound(ti.Height, 0)
	case cstypes.RoundStepNewRound:
		cs.enterPropose(ti.Height, 0)
	case cstypes.RoundStepPropose:
		cs.evsw.FireEvent(cstypes.EventTimeoutPropose{HRS: cs.RoundState.GetHRS()})
		cs.enterPrevote(ti.Height, ti.Round)
	case cstypes.RoundStepPrevoteWait:
		cs.evsw.FireEvent(cstypes.EventTimeoutWait{HRS: cs.RoundState.GetHRS()})
		cs.enterPrecommit(ti.Height, ti.Round)
	case cstypes.RoundStepPrecommitWait:
		cs.evsw.FireEvent(cstypes.EventTimeoutWait{HRS: cs.RoundState.GetHRS()})
		cs.enterPrecommit(ti.Height, ti.Round)
		cs.enterNewRound(ti.Height, ti.Round+1)
	default:
		panic(fmt.Sprintf("Invalid timeout step: %v", ti.Step))
	}
}

func (cs *ConsensusState) handleTxsAvailable() {
	cs.mtx.Lock()
	defer cs.mtx.Unlock()

	// We only need to do this for round 0.
	if cs.Round != 0 {
		return
	}

	switch cs.Step {
	case cstypes.RoundStepNewHeight: // timeoutCommit phase
		if cs.needProofBlock(cs.Height) {
			// enterPropose will be called by enterNewRound
			return
		}

		// +1ms to ensure RoundStepNewRound timeout always happens after RoundStepNewHeight
		timeoutCommit := cs.StartTime.Sub(tmtime.Now()) + 1*time.Millisecond
		cs.scheduleTimeout(timeoutCommit, cs.Height, 0, cstypes.RoundStepNewRound)
	case cstypes.RoundStepNewRound: // after timeoutCommit
		cs.enterPropose(cs.Height, 0)
	}
}

// -----------------------------------------------------------------------------
// State functions
// Used internally by handleTimeout and handleMsg to make state transitions

// Enter: `timeoutNewHeight` by startTime (commitTime+timeoutCommit),
//
//	or, if SkipTimeoutCommit==true, after receiving all precommits from (height,round-1)
//
// Enter: `timeoutPrecommits` after any +2/3 precommits from (height,round-1)
// Enter: +2/3 precommits for nil at (height,round-1)
// Enter: +2/3 prevotes any or +2/3 precommits for block or any from (height, round)
// NOTE: cs.StartTime was already set for height.
func (cs *ConsensusState) enterNewRound(height int64, round int) {
	logger := cs.Logger.With("height", height, "round", round)

	if cs.Height != height || round < cs.Round || (cs.Round == round && cs.Step != cstypes.RoundStepNewHeight) {
		logger.Debug(fmt.Sprintf("enterNewRound(%v/%v): Invalid args. Current step: %v/%v/%v", height, round, cs.Height, cs.Round, cs.Step))
		return
	}

	if now := tmtime.Now(); cs.StartTime.After(now) {
		logger.Info("Need to set a buffer and log message here for sanity.", "startTime", cs.StartTime, "now", now)
	}

	logger.Info(fmt.Sprintf("enterNewRound(%v/%v). Current: %v/%v/%v", height, round, cs.Height, cs.Round, cs.Step))

	// Increment validators if necessary
	validators := cs.Validators
	if cs.Round < round {
		validators = validators.Copy()
		validators.IncrementProposerPriority(round - cs.Round)
	}

	// Setup new round
	// we don't fire newStep for this step,
	// but we fire an event, so update the round step first
	cs.updateRoundStep(round, cstypes.RoundStepNewRound)
	cs.Validators = validators
	if round == 0 {
		// We've already reset these upon new height,
		// and meanwhile we might have received a proposal
		// for round 0.
	} else {
		logger.Info("Resetting Proposal info")
		cs.Proposal = nil
		cs.ProposalBlock = nil
		cs.ProposalBlockParts = nil
	}
	cs.Votes.SetRound(round + 1) // also track next round (round+1) to allow round-skipping
	cs.TriggeredTimeoutPrecommit = false

	cs.evsw.FireEvent(cs.EventNewRound())

	// Wait for txs to be available in the mempool
	// before we enterPropose in round 0. If the last block changed the app hash,
	// we may need an empty "proof" block, and enterPropose immediately.
	waitForTxs := cs.config.WaitForTxs() && round == 0 && !cs.needProofBlock(height)
	if waitForTxs {
		if cs.config.CreateEmptyBlocks && cs.config.CreateEmptyBlocksInterval > 0 {
			cs.scheduleTimeout(cs.config.CreateEmptyBlocksInterval, height, round,
				cstypes.RoundStepNewRound)
		}
		// else wait until mempool pings us.
	} else {
		cs.enterPropose(height, round)
	}
}

// needProofBlock returns true on the first height (so the genesis app hash is signed right away)
// and where the last block (height-1) caused the app hash to change.
func (cs *ConsensusState) needProofBlock(height int64) bool {
	if height < cs.state.InitialHeight {
		panic(fmt.Sprintf("needProofBlock: height %d < cs.state.InitialHeight %d", height, cs.state.InitialHeight))
	}
	// Genesis block of this chain: standard InitialHeight==1, hardfork InitialHeight>1.
	if height == cs.state.InitialHeight {
		return true
	}

	lastBlockMeta := cs.blockStore.LoadBlockMeta(height - 1)
	if lastBlockMeta == nil {
		panic(fmt.Sprintf("Failed to load block meta for height %d", height-1))
	}
	return !bytes.Equal(cs.state.AppHash, lastBlockMeta.Header.AppHash)
}

// Enter (CreateEmptyBlocks): from enterNewRound(height,round)
// Enter (CreateEmptyBlocks, CreateEmptyBlocksInterval > 0 ): after enterNewRound(height,round), after timeout of CreateEmptyBlocksInterval
// Enter (!CreateEmptyBlocks) : after enterNewRound(height,round), once txs are in the mempool
func (cs *ConsensusState) enterPropose(height int64, round int) {
	logger := cs.Logger.With("height", height, "round", round)

	if cs.Height != height || round < cs.Round || (cs.Round == round && cstypes.RoundStepPropose <= cs.Step) {
		logger.Debug(fmt.Sprintf("enterPropose(%v/%v): Invalid args. Current step: %v/%v/%v", height, round, cs.Height, cs.Round, cs.Step))
		return
	}
	logger.Info(fmt.Sprintf("enterPropose(%v/%v). Current: %v/%v/%v", height, round, cs.Height, cs.Round, cs.Step))

	defer func() {
		// Done enterPropose:
		cs.updateRoundStep(round, cstypes.RoundStepPropose)
		cs.newStep()

		// If we have the whole proposal + POL, then goto Prevote now.
		// else, we'll enterPrevote when the rest of the proposal is received (in AddProposalBlockPart),
		// or else after timeoutPropose
		if cs.isProposalComplete() {
			cs.enterPrevote(height, cs.Round)
		}
	}()

	// If we don't get the proposal and all block parts quick enough, enterPrevote
	cs.scheduleTimeout(cs.config.Propose(round), height, round, cstypes.RoundStepPropose)

	// Nothing more to do if we're not a validator
	if cs.privValidator == nil {
		logger.Debug("This node is not a validator")
		return
	}
	logger.Debug("This node is a validator")

	address := cs.privValidator.PubKey().Address()

	// if not a validator, we're done
	if !cs.Validators.HasAddress(address) {
		logger.Debug("This node is not a validator", "addr", address, "vals", cs.Validators)
		return
	}
	logger.Debug("This node is a validator")

	if cs.isProposer(address) {
		logger.Info("enterPropose: Our turn to propose", "proposer", cs.Validators.GetProposer().Address, "privValidator", cs.privValidator)
		cs.decideProposal(height, round)
	} else {
		logger.Info("enterPropose: Not our turn to propose", "proposer", cs.Validators.GetProposer().Address, "privValidator", cs.privValidator)
	}
}

func (cs *ConsensusState) isProposer(address crypto.Address) bool {
	return cs.Validators.GetProposer().Address == address
}

func (cs *ConsensusState) defaultDecideProposal(height int64, round int) {
	var block *types.Block
	var blockParts *types.PartSet

	// Decide on block
	if cs.ValidBlock != nil {
		// If there is valid block, choose that.
		block, blockParts = cs.ValidBlock, cs.ValidBlockParts
	} else {
		// Create a new proposal block from state/txs from the mempool.
		block, blockParts = cs.createProposalBlock()
		if block == nil { // on error
			return
		}
	}

	// Flush the WAL. Otherwise, we may not recompute the same proposal to sign, and the privValidator will refuse to sign anything.
	cs.wal.FlushAndSync()

	// Make proposal
	propBlockId := types.BlockID{Hash: block.Hash(), PartsHeader: blockParts.Header()}
	proposal := types.NewProposal(height, round, cs.ValidRound, propBlockId)
	if err := cs.privValidator.SignProposal(cs.state.ChainID, proposal); err == nil {
		// send proposal and block parts on internal msg queue
		cs.sendInternalMessage(msgInfo{&ProposalMessage{proposal}, ""})
		for i := range blockParts.Total() {
			part := blockParts.GetPart(i)
			cs.sendInternalMessage(msgInfo{&BlockPartMessage{cs.Height, cs.Round, part}, ""})
		}

		cs.Logger.Info(
			"Signed proposal",
			"height", height,
			"round", round,
			"proposal block ID", proposal.BlockID.String(),
			"proposal round", proposal.POLRound,
			"proposal timestamp", proposal.Timestamp.Unix(),
		)
	} else if goerrors.Is(err, client.ErrClientAlreadyClosed) {
		// The remote signer client was closed by the node,
		// so we panic to stop the receiveRoutine loop.
		panic(err)
	} else if !cs.replayMode {
		cs.Logger.Error("enterPropose: Error signing proposal", "height", height, "round", round, "err", err)
	}
}

// Returns true if the proposal block is complete &&
// (if POLRound was proposed, we have +2/3 prevotes from there).
func (cs *ConsensusState) isProposalComplete() bool {
	if cs.Proposal == nil || cs.ProposalBlock == nil {
		return false
	}
	// we have the proposal. if there's a POLRound,
	// make sure we have the prevotes from it too
	if cs.Proposal.POLRound < 0 {
		return true
	}
	// if this is false the proposer is lying or we haven't received the POL yet
	return cs.Votes.Prevotes(cs.Proposal.POLRound).HasTwoThirdsMajority()
}

// Create the next block to propose and return it.
// We really only need to return the parts, but the block
// is returned for convenience so we can log the proposal block.
// Returns nil block upon error.
// NOTE: keep it side-effect free for clarity.
func (cs *ConsensusState) createProposalBlock() (block *types.Block, blockParts *types.PartSet) {
	var commit *types.Commit
	switch {
	case cs.Height < cs.state.InitialHeight:
		panic(fmt.Sprintf("createProposalBlock: cs.Height %d < cs.state.InitialHeight %d", cs.Height, cs.state.InitialHeight))
	case cs.Height == cs.state.InitialHeight:
		// We're creating a proposal for the genesis block of this chain.
		// The commit is empty, but not nil.
		commit = types.NewCommit(types.BlockID{}, nil)
	case cs.LastCommit.HasTwoThirdsMajority():
		// Make the commit from LastCommit
		commit = cs.LastCommit.MakeCommit()
	default:
		// This shouldn't happen.
		cs.Logger.Error("enterPropose: Cannot propose anything: No commit for the previous block.")
		return
	}

	if telemetry.MetricsEnabled() {
		startTime := time.Now()
		defer func(t time.Time) {
			// Record as fractional milliseconds - otherwise the result will be truncated
			durationMs := float64(time.Since(t).Microseconds()) / 1000.0
			metrics.BuildBlockTimer.Record(context.Background(), int64(durationMs))
		}(startTime)
	}

	proposerAddr := cs.privValidator.PubKey().Address()
	return cs.blockExec.CreateProposalBlock(cs.Height, cs.state, commit, proposerAddr)
}

// Enter: `timeoutPropose` after entering Propose.
// Enter: proposal block and POL is ready.
// Prevote for LockedBlock if we're locked, or ProposalBlock if valid.
// Otherwise vote nil.
func (cs *ConsensusState) enterPrevote(height int64, round int) {
	if cs.Height != height || round < cs.Round || (cs.Round == round && cstypes.RoundStepPrevote <= cs.Step) {
		cs.Logger.Debug(fmt.Sprintf("enterPrevote(%v/%v): Invalid args. Current step: %v/%v/%v", height, round, cs.Height, cs.Round, cs.Step))
		return
	}

	defer func() {
		// Done enterPrevote:
		cs.updateRoundStep(round, cstypes.RoundStepPrevote)
		cs.newStep()
	}()

	cs.Logger.Info(fmt.Sprintf("enterPrevote(%v/%v). Current: %v/%v/%v", height, round, cs.Height, cs.Round, cs.Step))

	// Sign and broadcast vote as necessary
	cs.doPrevote(height, round)

	// Once `addVote` hits any +2/3 prevotes, we will go to PrevoteWait
	// (so we have more time to try and collect +2/3 prevotes for a single block)
}

func (cs *ConsensusState) defaultDoPrevote(height int64, round int) {
	logger := cs.Logger.With("height", height, "round", round)

	// If a block is locked, prevote that.
	if cs.LockedBlock != nil {
		logger.Info("enterPrevote: Block was locked")
		cs.signAddVote(types.PrevoteType, cs.LockedBlock.Hash(), cs.LockedBlockParts.Header())
		return
	}

	// If ProposalBlock is nil, prevote nil.
	if cs.ProposalBlock == nil {
		logger.Info("enterPrevote: ProposalBlock is nil")
		cs.signAddVote(types.PrevoteType, nil, types.PartSetHeader{})
		return
	}

	// Validate proposal block
	err := cs.validateProposalBlock()
	if err != nil {
		// ProposalBlock is invalid, prevote nil.
		logger.Error("enterPrevote: ProposalBlock is invalid", "err", err)
		cs.signAddVote(types.PrevoteType, nil, types.PartSetHeader{})
		return
	}

	// Prevote cs.ProposalBlock
	// NOTE: the proposal signature is validated when it is received,
	// and the proposal block parts are validated as they are received (against the merkle hash in the proposal)
	logger.Info("enterPrevote: ProposalBlock is valid")
	cs.signAddVote(types.PrevoteType, cs.ProposalBlock.Hash(), cs.ProposalBlockParts.Header())
}

// Enter: any +2/3 prevotes at next round.
func (cs *ConsensusState) enterPrevoteWait(height int64, round int) {
	logger := cs.Logger.With("height", height, "round", round)

	if cs.Height != height || round < cs.Round || (cs.Round == round && cstypes.RoundStepPrevoteWait <= cs.Step) {
		logger.Debug(fmt.Sprintf("enterPrevoteWait(%v/%v): Invalid args. Current step: %v/%v/%v", height, round, cs.Height, cs.Round, cs.Step))
		return
	}
	if !cs.Votes.Prevotes(round).HasTwoThirdsAny() {
		panic(fmt.Sprintf("enterPrevoteWait(%v/%v), but Prevotes does not have any +2/3 votes", height, round))
	}
	logger.Info(fmt.Sprintf("enterPrevoteWait(%v/%v). Current: %v/%v/%v", height, round, cs.Height, cs.Round, cs.Step))

	defer func() {
		// Done enterPrevoteWait:
		cs.updateRoundStep(round, cstypes.RoundStepPrevoteWait)
		cs.newStep()
	}()

	// Wait for some more prevotes; enterPrecommit
	cs.scheduleTimeout(cs.config.Prevote(round), height, round, cstypes.RoundStepPrevoteWait)
}

// Enter: `timeoutPrevote` after any +2/3 prevotes.
// Enter: `timeoutPrecommit` after any +2/3 precommits.
// Enter: +2/3 precomits for block or nil.
// Lock & precommit the ProposalBlock if we have enough prevotes for it (a POL in this round)
// else, unlock an existing lock and precommit nil if +2/3 of prevotes were nil,
// else, precommit nil otherwise.
func (cs *ConsensusState) enterPrecommit(height int64, round int) {
	logger := cs.Logger.With("height", height, "round", round)

	if cs.Height != height || round < cs.Round || (cs.Round == round && cstypes.RoundStepPrecommit <= cs.Step) {
		logger.Debug(fmt.Sprintf("enterPrecommit(%v/%v): Invalid args. Current step: %v/%v/%v", height, round, cs.Height, cs.Round, cs.Step))
		return
	}

	logger.Info(fmt.Sprintf("enterPrecommit(%v/%v). Current: %v/%v/%v", height, round, cs.Height, cs.Round, cs.Step))

	defer func() {
		// Done enterPrecommit:
		cs.updateRoundStep(round, cstypes.RoundStepPrecommit)
		cs.newStep()
	}()

	// check for a polka
	blockID, ok := cs.Votes.Prevotes(round).TwoThirdsMajority()

	// If we don't have a polka, we must precommit nil.
	if !ok {
		if cs.LockedBlock != nil {
			logger.Info("enterPrecommit: No +2/3 prevotes during enterPrecommit while we're locked. Precommitting nil")
		} else {
			logger.Info("enterPrecommit: No +2/3 prevotes during enterPrecommit. Precommitting nil.")
		}
		cs.signAddVote(types.PrecommitType, nil, types.PartSetHeader{})
		return
	}

	// At this point +2/3 prevoted for a particular block or nil.
	cs.evsw.FireEvent(cstypes.EventPolka{HRS: cs.RoundState.GetHRS()})

	// the latest POLRound should be this round.
	polRound, _ := cs.Votes.POLInfo()
	if polRound < round {
		panic(fmt.Sprintf("This POLRound should be %v but got %v", round, polRound))
	}

	// +2/3 prevoted nil. Unlock and precommit nil.
	if len(blockID.Hash) == 0 {
		if cs.LockedBlock == nil {
			logger.Info("enterPrecommit: +2/3 prevoted for nil.")
		} else {
			logger.Info("enterPrecommit: +2/3 prevoted for nil. Unlocking")
			cs.LockedRound = -1
			cs.LockedBlock = nil
			cs.LockedBlockParts = nil
			cs.evsw.FireEvent(cstypes.EventUnlock{HRS: cs.RoundState.GetHRS()})
		}
		cs.signAddVote(types.PrecommitType, nil, types.PartSetHeader{})
		return
	}

	// At this point, +2/3 prevoted for a particular block.

	// The polka may name our locked block under another cut: move the lock to
	// the BlockPartSizeBytes cut, or unlock and fall through.
	cs.repairLockedParts(logger, blockID)

	// If we're already locked on that block, precommit it, and update the LockedRound
	if cs.LockedBlock.HashesTo(blockID.Hash) && cs.LockedBlockParts.HasHeader(blockID.PartsHeader) {
		logger.Info("enterPrecommit: +2/3 prevoted locked block. Relocking")
		cs.LockedRound = round
		cs.evsw.FireEvent(cstypes.EventRelock{HRS: cs.RoundState.GetHRS()})
		cs.signAddVote(types.PrecommitType, blockID.Hash, blockID.PartsHeader)
		return
	}

	// If +2/3 prevoted for proposal block, stage and precommit it
	if cs.ProposalBlock.HashesTo(blockID.Hash) && cs.ProposalBlockParts.HasHeader(blockID.PartsHeader) {
		logger.Info("enterPrecommit: +2/3 prevoted proposal block. Locking", "hash", blockID.Hash)
		// Validate the block.
		if err := cs.validateProposalBlock(); err != nil {
			panic(fmt.Sprintf("enterPrecommit: +2/3 prevoted for an invalid block: %v", err))
		}
		cs.LockedRound = round
		cs.LockedBlock = cs.ProposalBlock
		cs.LockedBlockParts = cs.ProposalBlockParts
		cs.evsw.FireEvent(cstypes.EventLock{HRS: cs.RoundState.GetHRS()})
		cs.signAddVote(types.PrecommitType, blockID.Hash, blockID.PartsHeader)
		return
	}

	// There was a polka in this round for a block we don't have.
	// Fetch that block, unlock, and precommit nil.
	// The +2/3 prevotes for this round is the POL for our unlock.
	// TODO: In the future save the POL prevotes for justification.
	cs.LockedRound = -1
	cs.LockedBlock = nil
	cs.LockedBlockParts = nil
	// A header no whole block fills keeps the current part set, and peers send
	// parts only for the header the node announces.
	if !cs.ProposalBlockParts.HasHeader(blockID.PartsHeader) && blockID.PartsHeader.Total <= cs.maxBlockParts() {
		cs.ProposalBlock = nil
		cs.ProposalBlockParts = types.NewPartSetFromHeader(blockID.PartsHeader)
		cs.evsw.FireEvent(cs.EventNewValidBlock())
	}
	cs.evsw.FireEvent(cstypes.EventUnlock{HRS: cs.RoundState.GetHRS()})
	cs.signAddVote(types.PrecommitType, nil, types.PartSetHeader{})
}

// Enter: any +2/3 precommits for next round.
func (cs *ConsensusState) enterPrecommitWait(height int64, round int) {
	logger := cs.Logger.With("height", height, "round", round)

	if cs.Height != height || round < cs.Round || (cs.Round == round && cs.TriggeredTimeoutPrecommit) {
		logger.Debug(
			fmt.Sprintf(
				"enterPrecommitWait(%v/%v): Invalid args. "+
					"Current state is Height/Round: %v/%v, TriggeredTimeoutPrecommit:%v",
				height, round, cs.Height, cs.Round, cs.TriggeredTimeoutPrecommit))
		return
	}
	if !cs.Votes.Precommits(round).HasTwoThirdsAny() {
		panic(fmt.Sprintf("enterPrecommitWait(%v/%v), but Precommits does not have any +2/3 votes", height, round))
	}
	logger.Info(fmt.Sprintf("enterPrecommitWait(%v/%v). Current: %v/%v/%v", height, round, cs.Height, cs.Round, cs.Step))

	defer func() {
		// Done enterPrecommitWait:
		cs.TriggeredTimeoutPrecommit = true
		cs.updateRoundStep(cs.Round, cstypes.RoundStepPrecommitWait)
		cs.newStep()
	}()

	// Wait for some more precommits; enterNewRound
	cs.scheduleTimeout(cs.config.Precommit(round), height, round, cstypes.RoundStepPrecommitWait)
}

// Enter: +2/3 precommits for block
func (cs *ConsensusState) enterCommit(height int64, commitRound int) {
	logger := cs.Logger.With("height", height, "commitRound", commitRound)

	if cs.Height != height || cstypes.RoundStepCommit <= cs.Step {
		logger.Debug(fmt.Sprintf("enterCommit(%v/%v): Invalid args. Current step: %v/%v/%v", height, commitRound, cs.Height, cs.Round, cs.Step))
		return
	}
	logger.Info(fmt.Sprintf("enterCommit(%v/%v). Current: %v/%v/%v", height, commitRound, cs.Height, cs.Round, cs.Step))

	defer func() {
		// Done enterCommit:
		// keep cs.Round the same, commitRound points to the right Precommits set.
		cs.updateRoundStep(cs.Round, cstypes.RoundStepCommit)
		cs.CommitRound = commitRound
		cs.CommitTime = tmtime.Now()
		cs.newStep()

		// Maybe finalize immediately.
		cs.tryFinalizeCommit(height)
	}()

	blockID, ok := cs.Votes.Precommits(commitRound).TwoThirdsMajority()
	if !ok {
		panic("RunActionCommit() expects +2/3 precommits")
	}

	// The Locked* fields no longer matter.
	// Move them over to ProposalBlock if they match the commit hash,
	// otherwise they'll be cleared in updateToState.
	if cs.LockedBlock.HashesTo(blockID.Hash) && cs.LockedBlockParts.HasHeader(blockID.PartsHeader) {
		logger.Info("Commit is for locked block. Set ProposalBlock=LockedBlock", "blockHash", blockID.Hash)
		cs.ProposalBlock = cs.LockedBlock
		cs.ProposalBlockParts = cs.LockedBlockParts
	}

	cs.repairProposalParts(logger, blockID)

	// If we don't have the block being committed, set up to get it.
	if !cs.ProposalBlock.HashesTo(blockID.Hash) || !cs.ProposalBlockParts.HasHeader(blockID.PartsHeader) {
		if !cs.ProposalBlockParts.HasHeader(blockID.PartsHeader) {
			logger.Info("Commit is for a block we don't know about. Set ProposalBlock=nil", "proposal", cs.ProposalBlock.Hash(), "commit", blockID.Hash)
			// We're getting the wrong block.
			// Set up ProposalBlockParts and keep waiting.
			cs.ProposalBlock = nil
			cs.ProposalBlockParts = types.NewPartSetFromHeader(blockID.PartsHeader)
			cs.evsw.FireEvent(cs.EventNewValidBlock())
		} else if cs.ProposalBlock == nil && cs.ProposalBlockParts.IsComplete() {
			// A check in addProposalBlockPart dropped the block these parts
			// carry, and no further part arrives to decode it again.
			var err error
			if cs.ProposalBlock, err = cs.decodeBlockParts(cs.ProposalBlockParts, blockID.Hash); goerrors.Is(err, errLastCommitPending) {
				logger.Info("Waiting for precommits of the committed block's last commit", "want", cs.commitFetch.want)
			} else if err != nil {
				logger.Error("Failed to decode the committed block from its parts", "err", err)
			}
		}
		// else {
		// We just need to keep waiting.
		// }
	}
}

// repairLockedParts swaps LockedBlockParts for LockedBlock's BlockPartSizeBytes
// cut when blockID names the locked block under that cut, or unlocks and
// returns true when blockID names the locked block under any other cut.
func (cs *ConsensusState) repairLockedParts(logger *slog.Logger, blockID types.BlockID) (unlocked bool) {
	if !cs.LockedBlock.HashesTo(blockID.Hash) || cs.LockedBlockParts.HasHeader(blockID.PartsHeader) {
		return false
	}
	if partSet := cs.LockedBlock.MakePartSet(types.BlockPartSizeBytes); partSet.HasHeader(blockID.PartsHeader) {
		logger.Info("Locked block under a different parts header. Rebuilding locked parts", "hash", blockID.Hash)
		cs.LockedBlockParts = partSet
		// The node proposes its valid block, so keep it on the cut it prevotes.
		if cs.ValidBlock.HashesTo(blockID.Hash) {
			cs.ValidBlockParts = partSet
		}
		return false
	}
	logger.Info("Locked block whose parts header cannot be rebuilt. Unlocking", "hash", blockID.Hash)
	cs.LockedRound = -1
	cs.LockedBlock = nil
	cs.LockedBlockParts = nil
	return true
}

// repairProposalParts swaps ProposalBlockParts for ProposalBlock's
// BlockPartSizeBytes cut when blockID names the block under that cut, or drops
// the block when blockID names it under any other cut. A header no whole block
// fills is left to the caller, so addVote keeps the block as its swap does.
func (cs *ConsensusState) repairProposalParts(logger *slog.Logger, blockID types.BlockID) {
	if !cs.ProposalBlock.HashesTo(blockID.Hash) || cs.ProposalBlockParts.HasHeader(blockID.PartsHeader) ||
		blockID.PartsHeader.Total > cs.maxBlockParts() {
		return
	}
	if partSet := cs.ProposalBlock.MakePartSet(types.BlockPartSizeBytes); partSet.HasHeader(blockID.PartsHeader) {
		logger.Info("Proposal block under a different parts header. Rebuilding parts", "hash", blockID.Hash)
		cs.ProposalBlockParts = partSet
	} else {
		logger.Info("Proposal block whose parts header cannot be rebuilt. Set ProposalBlock=nil", "hash", blockID.Hash)
		cs.ProposalBlock = nil
	}
}

// decodeBlockParts decodes the block the complete parts carry, or returns nil
// on a failed decode unless the block is a valid one hashing to keepHash. It
// returns errLastCommitPending for a block with a LastCommitRef while the node
// lacks part of the commit the ref names.
func (cs *ConsensusState) decodeBlockParts(parts *types.PartSet, keepHash []byte) (*types.Block, error) {
	var block *types.Block
	_, err := amino.UnmarshalSizedReader(
		parts.GetReader(),
		&block,
		cs.state.ConsensusParams.Block.MaxDataBytes,
	)
	if block != nil {
		// A ref beside a commit is a field past the block's end, and a failed
		// decode as any other.
		if block.DropStrayCommitRef() && err == nil {
			err = errStrayLastCommitRef
		}
	}
	if err != nil && !block.HashesTo(keepHash) {
		return nil, err
	}
	// A block with a LastCommitRef is whole only with the commit it names.
	if block != nil {
		if err := cs.attachLastCommit(block, parts.Header()); err != nil {
			return nil, err
		}
	}
	if err == nil {
		return block, nil
	}
	// The decode fills the block in place before it fails, so a trailing field
	// leaves a whole block.
	if block.HashesTo(keepHash) && cs.state.ValidateBlock(block) == nil {
		cs.Logger.Error("Keeping a block its parts fail to decode", "err", err)
		return block, nil
	}
	return nil, err
}

// relockOnOwnPrecommit locks on the block a replayed precommit of the node's
// own names, when addProposalBlockPart refused that block's parts. A WAL an
// earlier binary wrote can hold such a precommit, and that binary locked on the
// block before signing, so lock on it again unless a later round holds a
// prevote majority for anything but the precommitted block and parts: one for
// another block or nil unlocked that binary, and one for the same block under
// other parts unlocks this one.
func (cs *ConsensusState) relockOnOwnPrecommit(vote *types.Vote) {
	if !cs.droppedParts.HasHeader(vote.BlockID.PartsHeader) || vote.Round <= cs.LockedRound ||
		cs.privValidator == nil || vote.ValidatorAddress != cs.privValidator.PubKey().Address() ||
		cs.polkaAfter(vote.Round, vote.BlockID) {
		return
	}
	block, err := cs.decodeBlockParts(cs.droppedParts, vote.BlockID.Hash)
	if err != nil || !block.HashesTo(vote.BlockID.Hash) {
		return
	}
	cs.Logger.Info("Locking on the block the node's own precommit names", "hash", vote.BlockID.Hash, "round", vote.Round)
	cs.LockedRound = vote.Round
	cs.LockedBlock = block
	cs.LockedBlockParts = cs.droppedParts
}

// polkaAfter reports whether a round after round, up to the current one, holds
// a prevote majority for anything but blockID.
func (cs *ConsensusState) polkaAfter(round int, blockID types.BlockID) bool {
	for r := round + 1; r <= cs.Round; r++ {
		if polka, ok := cs.Votes.Prevotes(r).TwoThirdsMajority(); ok && !polka.Equals(blockID) {
			return true
		}
	}
	return false
}

// If we have the block AND +2/3 commits for it, finalize.
func (cs *ConsensusState) tryFinalizeCommit(height int64) {
	logger := cs.Logger.With("height", height)

	if cs.Height != height {
		panic(fmt.Sprintf("tryFinalizeCommit() cs.Height: %v vs height: %v", cs.Height, height))
	}

	blockID, ok := cs.Votes.Precommits(cs.CommitRound).TwoThirdsMajority()
	if !ok || len(blockID.Hash) == 0 {
		logger.Error("Attempt to finalize failed. There was no +2/3 majority, or +2/3 was for <nil>.")
		return
	}
	if !cs.ProposalBlock.HashesTo(blockID.Hash) {
		// TODO: this happens every time if we're not a validator (ugly logs)
		// TODO: ^^ wait, why does it matter that we're a validator?
		logger.Info("Attempt to finalize failed. We don't have the commit block.", "proposal-block", cs.ProposalBlock.Hash(), "commit-block", blockID.Hash)
		return
	}

	//	go
	cs.finalizeCommit(height)
}

// Increment height and goto cstypes.RoundStepNewHeight
func (cs *ConsensusState) finalizeCommit(height int64) {
	if cs.Height != height || cs.Step != cstypes.RoundStepCommit {
		cs.Logger.Debug(fmt.Sprintf("finalizeCommit(%v): Invalid args. Current step: %v/%v/%v", height, cs.Height, cs.Round, cs.Step))
		return
	}

	blockID, ok := cs.Votes.Precommits(cs.CommitRound).TwoThirdsMajority()
	block, blockParts := cs.ProposalBlock, cs.ProposalBlockParts

	if !ok {
		panic("Cannot finalizeCommit, commit does not have two thirds majority")
	}
	if !blockParts.HasHeader(blockID.PartsHeader) {
		panic("Expected ProposalBlockParts header to be commit header")
	}
	if !block.HashesTo(blockID.Hash) {
		panic("Cannot finalizeCommit, ProposalBlock does not hash to commit hash")
	}
	if err := cs.validateProposalBlock(); err != nil {
		panic(fmt.Sprintf("+2/3 committed an invalid block: %v", err))
	}

	cs.Logger.Info(
		"Finalizing commit of block",
		"root", block.AppHash,
		"height", block.Height,
		"hash", block.Hash(),
		"num txs", block.NumTxs,
	)

	// Save to blockStore.
	if cs.blockStore.Height() < block.Height {
		// NOTE: the seenCommit is local justification to commit this block,
		// but may differ from the LastCommit included in the next block
		precommits := cs.Votes.Precommits(cs.CommitRound)
		seenCommit := precommits.MakeCommit()
		cs.blockStore.SaveBlock(block, blockParts, seenCommit)
	} else {
		// Happens during replay if we already saved the block but didn't commit
		cs.Logger.Info("Calling finalizeCommit on already stored block", "height", block.Height)
	}

	// Write MetaMessage{Height+1} for this height, implying that the
	// blockstore has saved the block for height Height.
	//
	// If we crash before writing this meta message, we will recover by
	// running ApplyBlock during the ABCI handshake when we restart.  If we
	// didn't save the block to the blockstore before writing
	// EndHeightMessage{}, we'd have to change WAL replay -- currently it
	// complains about replaying for heights where a #{"h"} entry already
	// exists.
	//
	// Either way, the ConsensusState should not be resumed until we
	// successfully call ApplyBlock (ie. later here, or in Handshake after
	// restart).
	meta := walm.MetaMessage{Height: height + 1}
	if err := cs.wal.WriteMetaSync(meta); err != nil { // NOTE: fsync
		panic(fmt.Sprintf("Failed to write %v msg to consensus wal due to %v. Check your FS and restart the node", meta, err))
	}

	// Create a copy of the state for staging and an event cache for txs.
	stateCopy := cs.state.Copy()

	// Execute and commit the block, update and save the state, and update the mempool.
	// NOTE The block.AppHash wont reflect these txs until the next block.
	var err error
	stateCopy, err = cs.blockExec.ApplyBlock(stateCopy, types.BlockID{Hash: block.Hash(), PartsHeader: blockParts.Header()}, block)
	if err != nil {
		cs.Logger.Error("Error on ApplyBlock. Did the application crash? Please restart tendermint", "err", err)
		err := osm.Kill()
		if err != nil {
			cs.Logger.Error("Failed to kill this process - please do so manually", "err", err)
		}
		return
	}

	// NewHeightStep!
	cs.updateToState(stateCopy)

	// cs.StartTime is already set.
	// Schedule Round0 to start soon.
	cs.scheduleRound0(&cs.RoundState)

	// By here,
	// * cs.Height has been increment to height+1
	// * cs.Step is now cstypes.RoundStepNewHeight
	// * cs.StartTime is set to when we will start round0.

	// Log the telemetry
	cs.logTelemetry(block)
}

// -----------------------------------------------------------------------------

func (cs *ConsensusState) defaultSetProposal(proposal *types.Proposal) error {
	// Already have one
	// TODO: possibly catch double proposals
	if cs.Proposal != nil {
		return nil
	}

	// Does not apply
	if proposal.Height != cs.Height || proposal.Round != cs.Round {
		return nil
	}

	// Verify POLRound, which must be -1 or in range [0, proposal.Round).
	if proposal.POLRound < -1 ||
		(proposal.POLRound >= 0 && proposal.POLRound >= proposal.Round) {
		return ErrInvalidProposalPOLRound
	}

	// Verify signature
	if !cs.Validators.GetProposer().PubKey.VerifyBytes(proposal.SignBytes(cs.state.ChainID), proposal.Signature) {
		return ErrInvalidProposalSignature
	}

	if maxParts := cs.maxBlockParts(); proposal.BlockID.PartsHeader.Total > maxParts {
		cs.Logger.Error("Proposal declares more block parts than a whole block can hold",
			"height", proposal.Height,
			"round", proposal.Round,
			"total", proposal.BlockID.PartsHeader.Total,
			"max", maxParts,
		)
		return ErrInvalidProposalPartSetHeader
	}

	cs.Proposal = proposal
	// We don't update cs.ProposalBlockParts if it is already set.
	// This happens if we're already in cstypes.RoundStepCommit or if there is a valid block in the current round.
	// TODO: We can check if Proposal is for a different block as this is a sign of misbehavior!
	if cs.ProposalBlockParts == nil {
		cs.ProposalBlockParts = types.NewPartSetFromHeader(proposal.BlockID.PartsHeader)
	}

	cs.Logger.Info(
		"Received proposal",
		"height", proposal.Height,
		"round", proposal.Round,
		"proposal block ID", proposal.BlockID.String(),
		"proposal round", proposal.POLRound,
		"proposal timestamp", proposal.Timestamp.Unix(),
	)

	return nil
}

// maxBlockParts returns the parts a block of Block.MaxDataBytes chunks to:
// ValidateBasic allows MaxBlockPartsCount, but no honest block is larger. A WAL
// replay allows MaxBlockPartsCount: the node's own WAL can hold a block past the
// ceiling that an earlier binary locked on, for relockOnOwnPrecommit to restore.
func (cs *ConsensusState) maxBlockParts() int {
	if cs.replayMode {
		return types.MaxBlockPartsCount
	}
	return int((cs.state.ConsensusParams.Block.MaxDataBytes + types.BlockPartSizeBytes - 1) / types.BlockPartSizeBytes)
}

// NOTE: block is not necessarily valid.
// Asynchronously triggers either enterPrevote (before we timeout of propose) or tryFinalizeCommit, once we have the full block.
func (cs *ConsensusState) addProposalBlockPart(msg *BlockPartMessage, peerID p2pTypes.ID) (added bool, err error) {
	height, round, part := msg.Height, msg.Round, msg.Part

	// Blocks might be reused, so round mismatch is OK
	if cs.Height != height {
		cs.Logger.Debug("Received block part from wrong height", "height", height, "round", round)
		return false, nil
	}

	// We're not expecting a block part.
	if cs.ProposalBlockParts == nil {
		// NOTE: this can happen when we've gone to a higher round and
		// then receive parts from the previous round - not necessarily a bad peer.
		cs.Logger.Info("Received a block part when we're not expecting any",
			"height", height, "round", round, "index", part.Index, "peer", peerID)
		return false, nil
	}

	added, err = cs.ProposalBlockParts.AddPart(part)
	if err != nil {
		return added, err
	}
	if added && cs.ProposalBlockParts.IsComplete() {
		// Added and completed!
		return added, cs.handleCompleteProposalParts(height, round)
	}
	return added, nil
}

// handleCompleteProposalParts decodes the block the complete ProposalBlockParts
// carry and moves on with it: to prevote before the propose step times out, or
// to finalize the commit the node waits to. addLastCommitSig calls it again
// for parts whose block lacked precommits of its last commit.
func (cs *ConsensusState) handleCompleteProposalParts(height int64, round int) (err error) {
	var committedHash []byte
	if cs.Step == cstypes.RoundStepCommit {
		blockID, _ := cs.Votes.Precommits(cs.CommitRound).TwoThirdsMajority()
		committedHash = blockID.Hash
	}
	if cs.ProposalBlock, err = cs.decodeBlockParts(cs.ProposalBlockParts, committedHash); err != nil {
		cs.droppedParts = cs.ProposalBlockParts
		if goerrors.Is(err, errLastCommitPending) {
			cs.Logger.Info("Received complete proposal block parts, waiting for precommits of its last commit",
				"height", height, "round", round, "want", cs.commitFetch.want)
			return nil
		}
		return err
	}
	// Part proofs only check the proposer's root, and fast sync re-chunks the
	// block. The commit step skips both checks: +2/3 precommitted the header.
	if cs.Step != cstypes.RoundStepCommit {
		// Hash() fills a header hash the encoding left out, so check the
		// block as decoded, before anything hashes it.
		if err = cs.ProposalBlock.ValidateBasic(); err != nil {
			cs.Logger.Error("Proposal block is invalid as decoded", "height", height, "round", round, "err", err)
			cs.ProposalBlock = nil
			cs.droppedParts = cs.ProposalBlockParts
			return err
		}
		if canonical := cs.ProposalBlock.MakePartSet(types.BlockPartSizeBytes).Header(); !cs.ProposalBlockParts.HasHeader(canonical) {
			cs.Logger.Error("Proposal block parts are not the canonical chunking of the block",
				"height", height,
				"round", round,
				"blockHash", cs.ProposalBlock.Hash(),
				"proposed", cs.ProposalBlockParts.Header(),
				"canonical", canonical,
			)
			// Holding no block keeps the node from prevoting this one.
			cs.ProposalBlock = nil
			cs.droppedParts = cs.ProposalBlockParts
			return ErrInvalidProposalPartSetHeader
		}
	}
	// NOTE: it's possible to receive complete proposal blocks for future rounds without having the proposal
	cs.Logger.Info("Received complete proposal block", "height", cs.ProposalBlock.Height, "hash", cs.ProposalBlock.Hash())
	cs.evsw.FireEvent(cs.EventCompleteProposal())

	// Update Valid* if we can.
	prevotes := cs.Votes.Prevotes(cs.Round)
	blockID, hasTwoThirds := prevotes.TwoThirdsMajority()
	if hasTwoThirds && !blockID.IsZero() && (cs.ValidRound < cs.Round) {
		if cs.ProposalBlock.HashesTo(blockID.Hash) {
			cs.Logger.Info("Updating valid block to new proposal block",
				"valid-round", cs.Round, "valid-block-hash", cs.ProposalBlock.Hash())
			cs.ValidRound = cs.Round
			cs.ValidBlock = cs.ProposalBlock
			cs.ValidBlockParts = cs.ProposalBlockParts
		}
		// TODO: In case there is +2/3 majority in Prevotes set for some
		// block and cs.ProposalBlock contains different block, either
		// proposer is faulty or voting power of faulty processes is more
		// than 1/3. We should trigger in the future accountability
		// procedure at this point.
	}

	if cs.Step <= cstypes.RoundStepPropose && cs.isProposalComplete() {
		// Move onto the next step
		cs.enterPrevote(height, cs.Round)
		if hasTwoThirds { // this is optimisation as this will be triggered when prevote is added
			cs.enterPrecommit(height, cs.Round)
		}
	} else if cs.Step == cstypes.RoundStepCommit {
		// If we're waiting on the proposal block...
		cs.tryFinalizeCommit(height)
	}
	return nil
}

// Attempt to add the vote. if its a duplicate signature, dupeout the validator
func (cs *ConsensusState) tryAddVote(vote *types.Vote, peerID p2pTypes.ID) bool {
	added, err := cs.addVote(vote, peerID)
	if err != nil {
		// If the vote height is off, we'll just ignore it,
		// But if it's a conflicting sig, add it to the cs.evpool.
		// If it's otherwise invalid, punish peer.
		if goerrors.Is(err, ErrVoteHeightMismatch) {
			return added
		}

		var voteErr *types.VoteConflictingVotesError
		if goerrors.As(err, &voteErr) {
			addr := cs.privValidator.PubKey().Address()
			if vote.ValidatorAddress == addr {
				cs.Logger.Error("Found conflicting vote from ourselves. Did you unsafe_reset a validator?",
					"height", vote.Height,
					"round", vote.Round,
					"type", vote.Type,
					"voteA", voteErr.VoteA,
					"voteB", voteErr.VoteB)
				return added
			}

			// report conflicting votes to the evidence pool
			cs.evpool.ReportConflictingVotes(voteErr.VoteA, voteErr.VoteB)
			cs.Logger.Warn("Found and sent conflicting votes to the evidence pool",
				"peer", peerID,
				"validator", vote.ValidatorAddress,
				"height", vote.Height,
				"round", vote.Round,
				"type", vote.Type,
				"voteA", voteErr.VoteA,
				"voteB", voteErr.VoteB,
			)
			return added
		}

		// Either
		// 1) bad peer OR
		// 2) not a bad peer? this can also err sometimes with "Unexpected step" OR
		// 3) tmkms use with multiple validators connecting to a single tmkms instance (https://github.com/tendermint/tendermint/issues/3839).
		cs.Logger.Info("Error attempting to add vote", "err", err)
		return added
	}
	return added
}

// -----------------------------------------------------------------------------

func (cs *ConsensusState) addVote(vote *types.Vote, peerID p2pTypes.ID) (added bool, err error) {
	cs.Logger.Debug("addVote", "voteHeight", vote.Height, "voteType", vote.Type, "valIndex", vote.ValidatorIndex, "csHeight", cs.Height)

	// A precommit for the previous height?
	// These come in while we wait timeoutCommit
	if vote.Height+1 == cs.Height {
		if !(cs.Step == cstypes.RoundStepNewHeight && vote.Type == types.PrecommitType) {
			// TODO: give the reason ..
			// fmt.Errorf("tryAddVote: Wrong height, not a LastCommit straggler commit.")
			return added, ErrVoteHeightMismatch
		}
		if cs.LastCommit == nil {
			return added, ErrVoteHeightMismatch
		}
		added, err = cs.LastCommit.AddVote(vote)
		if !added {
			return added, err
		}

		cs.Logger.Info(fmt.Sprintf("Added to lastPrecommits: %v", cs.LastCommit.StringShort()))
		cs.evsw.FireEvent(types.EventVote{Vote: vote})

		// if we can skip timeoutCommit and have all the votes now,
		if cs.config.SkipTimeoutCommit && cs.LastCommit.HasAll() {
			// go straight to new round (skip timeout commit)
			// cs.scheduleTimeout(time.Duration(0), cs.Height, 0, cstypes.RoundStepNewHeight)
			cs.enterNewRound(cs.Height, 0)
		}

		return
	}

	// Height mismatch is ignored.
	// Not necessarily a bad peer, but not favourable behaviour.
	if vote.Height != cs.Height {
		err = ErrVoteHeightMismatch
		cs.Logger.Info("Vote ignored and not added", "voteHeight", vote.Height, "csHeight", cs.Height, "peerID", peerID)
		return
	}

	height := cs.Height
	added, err = cs.Votes.AddVote(vote, peerID)
	if !added {
		// Either duplicate, or error upon cs.Votes.AddByIndex()
		return
	}

	cs.evsw.FireEvent(types.EventVote{Vote: vote})

	switch vote.Type {
	case types.PrevoteType:
		prevotes := cs.Votes.Prevotes(vote.Round)
		cs.Logger.Debug(
			"Added to prevote",
			"type", vote.Type,
			"vote height", vote.Height,
			"vote round", vote.Round,
			"prevotes", prevotes.StringShort(),
		)

		// If +2/3 prevotes for a block or nil for *any* round:
		if blockID, ok := prevotes.TwoThirdsMajority(); ok {
			// There was a polka!
			// If we're locked but this is a recent polka, unlock.
			// If it matches our ProposalBlock, update the ValidBlock

			// Unlock if `cs.LockedRound < vote.Round <= cs.Round`
			// NOTE: If vote.Round > cs.Round, we'll deal with it when we get to vote.Round
			if (cs.LockedBlock != nil) &&
				(cs.LockedRound < vote.Round) &&
				(vote.Round <= cs.Round) {
				// A polka for our locked block under another cut moves the lock to the
				// BlockPartSizeBytes cut, or unlocks.
				unlocked := cs.repairLockedParts(cs.Logger.With("lockedRound", cs.LockedRound, "POLRound", vote.Round), blockID)
				if !unlocked && !cs.LockedBlock.HashesTo(blockID.Hash) {
					cs.Logger.Info("Unlocking because of POL.", "lockedRound", cs.LockedRound, "POLRound", vote.Round)
					cs.LockedRound = -1
					cs.LockedBlock = nil
					cs.LockedBlockParts = nil
					unlocked = true
				}
				if unlocked {
					cs.evsw.FireEvent(cstypes.EventUnlock{HRS: cs.RoundState.GetHRS()})
				}
			}

			// Update Valid* if we can.
			// NOTE: our proposal block may be nil or not what received a polka..
			if len(blockID.Hash) != 0 && (cs.ValidRound < vote.Round) && (vote.Round == cs.Round) {
				cs.repairProposalParts(cs.Logger, blockID)
				if cs.ProposalBlock.HashesTo(blockID.Hash) {
					cs.Logger.Info(
						"Updating ValidBlock because of POL.", "validRound", cs.ValidRound, "POLRound", vote.Round)
					cs.ValidRound = vote.Round
					cs.ValidBlock = cs.ProposalBlock
					cs.ValidBlockParts = cs.ProposalBlockParts
				} else {
					cs.Logger.Info(
						"Valid block we don't know about. Set ProposalBlock=nil",
						"proposal", cs.ProposalBlock.Hash(), "blockId", blockID.Hash)
					// We're getting the wrong block.
					cs.ProposalBlock = nil
				}
				if !cs.ProposalBlockParts.HasHeader(blockID.PartsHeader) && blockID.PartsHeader.Total <= cs.maxBlockParts() {
					// The block held came from other parts: kept, the node would
					// precommit this header, then halt saving it with no parts.
					cs.ProposalBlock = nil
					cs.ProposalBlockParts = types.NewPartSetFromHeader(blockID.PartsHeader)
				}
				if cs.ProposalBlockParts != nil {
					cs.evsw.FireEvent(cs.EventNewValidBlock())
				}
			}
		}

		// If +2/3 prevotes for *anything* for future round:
		switch {
		case cs.Round < vote.Round && prevotes.HasTwoThirdsAny():
			// Round-skip if there is any 2/3+ of votes ahead of us
			cs.enterNewRound(height, vote.Round)
		case cs.Round == vote.Round && cstypes.RoundStepPrevote <= cs.Step: // current round
			blockID, ok := prevotes.TwoThirdsMajority()
			if ok && (cs.isProposalComplete() || len(blockID.Hash) == 0) {
				cs.enterPrecommit(height, vote.Round)
			} else if prevotes.HasTwoThirdsAny() {
				cs.enterPrevoteWait(height, vote.Round)
			}
		case cs.Proposal != nil && 0 <= cs.Proposal.POLRound && cs.Proposal.POLRound == vote.Round:
			// If the proposal is now complete, enter prevote of cs.Round.
			if cs.isProposalComplete() {
				cs.enterPrevote(height, cs.Round)
			}
		}

	case types.PrecommitType:
		precommits := cs.Votes.Precommits(vote.Round)
		cs.Logger.Debug(
			"Added to precommit",
			"type", vote.Type,
			"vote height", vote.Height,
			"vote round", vote.Round,
			"precommits", precommits.StringShort(),
		)

		cs.relockOnOwnPrecommit(vote)

		blockID, ok := precommits.TwoThirdsMajority()
		if ok {
			// Executed as TwoThirdsMajority could be from a higher round
			cs.enterNewRound(height, vote.Round)
			cs.enterPrecommit(height, vote.Round)
			if len(blockID.Hash) != 0 {
				cs.enterCommit(height, vote.Round)
				if cs.config.SkipTimeoutCommit && precommits.HasAll() {
					cs.enterNewRound(cs.Height, 0)
				}
			} else {
				cs.enterPrecommitWait(height, vote.Round)
			}
		} else if cs.Round <= vote.Round && precommits.HasTwoThirdsAny() {
			cs.enterNewRound(height, vote.Round)
			cs.enterPrecommitWait(height, vote.Round)
		}

	default:
		panic(fmt.Sprintf("Unexpected vote type %X", vote.Type)) // go-amino should prevent this.
	}

	return added, err
}

func (cs *ConsensusState) signVote(type_ types.SignedMsgType, hash []byte, header types.PartSetHeader) (*types.Vote, error) {
	// Flush the WAL. Otherwise, we may not recompute the same vote to sign, and the privValidator will refuse to sign anything.
	cs.wal.FlushAndSync()

	address := cs.privValidator.PubKey().Address()
	valIndex, _ := cs.Validators.GetByAddress(address)

	vote := &types.Vote{
		ValidatorAddress: address,
		ValidatorIndex:   valIndex,
		Height:           cs.Height,
		Round:            cs.Round,
		Timestamp:        cs.voteTime(),
		Type:             type_,
		BlockID:          types.BlockID{Hash: hash, PartsHeader: header},
	}
	err := cs.privValidator.SignVote(cs.state.ChainID, vote)
	return vote, err
}

// maxVoteTime is the latest time amino encodes, 9999-12-31T23:59:59.999999999Z.
var maxVoteTime = time.Unix(253402300799, 999999999).UTC()

func (cs *ConsensusState) voteTime() time.Time {
	now := tmtime.Now()
	minVoteTime := now
	// TODO: We should remove next line in case we don't vote for v in case cs.ProposalBlock == nil,
	// even if cs.LockedBlock != nil. See https://github.com/tendermint/spec.
	timeIota := time.Duration(cs.state.ConsensusParams.Block.TimeIotaMS) * time.Millisecond
	if cs.LockedBlock != nil {
		// See the BFT time spec https://docs.cometbft.com/v0.38/spec/consensus/bft-time
		minVoteTime = cs.LockedBlock.Time.Add(timeIota)
	} else if cs.ProposalBlock != nil && cs.validateProposalBlock() == nil {
		// An invalid block's time is its proposer's pick, and nil votes count
		// toward the next block's time, so only a valid block sets the floor.
		minVoteTime = cs.ProposalBlock.Time.Add(timeIota)
	}
	// Past maxVoteTime, Vote.SignBytes panics and halts consensus.
	if minVoteTime.After(maxVoteTime) {
		minVoteTime = maxVoteTime
	}

	if now.After(minVoteTime) {
		return now
	}
	return minVoteTime
}

// validateProposalBlock runs ValidateBlock on cs.ProposalBlock once per block.
func (cs *ConsensusState) validateProposalBlock() error {
	if cs.proposalChecked != cs.ProposalBlock {
		cs.proposalChecked = cs.ProposalBlock
		cs.proposalCheck = cs.state.ValidateBlock(cs.ProposalBlock)
	}
	return cs.proposalCheck
}

func (cs *ConsensusState) existingSignedVote(type_ types.SignedMsgType, address crypto.Address) *types.Vote {
	var voteSet *types.VoteSet
	switch type_ {
	case types.PrevoteType:
		voteSet = cs.Votes.Prevotes(cs.Round)
	case types.PrecommitType:
		voteSet = cs.Votes.Precommits(cs.Round)
	default:
		panic(fmt.Sprintf("Unexpected vote type %X", type_))
	}

	return voteSet.GetByAddress(address)
}

// sign the vote and publish on internalMsgQueue
func (cs *ConsensusState) signAddVote(type_ types.SignedMsgType, hash []byte, header types.PartSetHeader) {
	// if we don't have a key or we're not in the validator set, do nothing
	if cs.privValidator == nil {
		return
	}

	address := cs.privValidator.PubKey().Address()
	if !cs.Validators.HasAddress(address) {
		return
	}

	// Avoid re-signing a vote we've already signed for this round; see ADR tm2/adr/pr5348_consensus_avoid_resign.md.
	blockID := types.BlockID{Hash: hash, PartsHeader: header}
	if existing := cs.existingSignedVote(type_, address); existing != nil {
		if existing.BlockID.Equals(blockID) {
			cs.Logger.Info(
				"Reusing known self vote from vote set",
				"height", existing.Height,
				"round", existing.Round,
				"type", existing.Type,
				"validator address", existing.ValidatorAddress,
				"validator index", existing.ValidatorIndex,
			)
			return
		}

		logFn := cs.Logger.Error
		if cs.replayMode {
			logFn = cs.Logger.Warn
		}
		logFn(
			"Refusing to sign conflicting self vote",
			"height", cs.Height,
			"round", cs.Round,
			"type", type_,
			"validator address", address,
			"existing block ID", existing.BlockID,
			"new block ID", blockID,
		)
		return
	}

	vote, err := cs.signVote(type_, hash, header)
	if err == nil {
		cs.sendInternalMessage(msgInfo{&VoteMessage{vote}, ""})

		cs.Logger.Info(
			"Signed and pushed vote",
			"height", cs.Height,
			"round", cs.Round,
			"type", vote.Type,
			"timestamp", vote.Timestamp.String(),
			"height", vote.Height,
			"round", vote.Round,
			"validator address", vote.ValidatorAddress,
			"validator index", vote.ValidatorIndex,
		)
	} else if goerrors.Is(err, client.ErrClientAlreadyClosed) {
		// The remote signer client was closed by the node,
		// so we panic to stop the receiveRoutine loop.
		panic(err)
	} else /* if !cs.replayMode */ {
		cs.Logger.Error("Error signing vote", "height", cs.Height, "round", cs.Round, "vote", vote, "err", err)
	}
}

// logTelemetry logs the consensus state telemetry
func (cs *ConsensusState) logTelemetry(block *types.Block) {
	if !telemetry.MetricsEnabled() {
		return
	}

	// Log the validator telemetry
	metrics.ValidatorsCount.Record(context.Background(), int64(cs.Validators.Size()))
	metrics.ValidatorsVotingPower.Record(context.Background(), cs.Validators.TotalVotingPower())

	// Log the block telemetry
	if block.Height > 1 {
		if lastBlockMeta := cs.blockStore.LoadBlockMeta(block.Height - 1); lastBlockMeta != nil {
			metrics.BlockInterval.Record(
				context.Background(),
				int64(block.Time.Sub(lastBlockMeta.Header.Time).Seconds()),
			)
		}
	}

	metrics.BlockTxs.Record(context.Background(), block.TotalTxs)
	metrics.BlockSizeBytes.Record(context.Background(), int64(block.Size()))
}

// ---------------------------------------------------------

func CompareHRS(h1 int64, r1 int, s1 cstypes.RoundStepType, h2 int64, r2 int, s2 cstypes.RoundStepType) int {
	if h1 < h2 {
		return -1
	} else if h1 > h2 {
		return 1
	}
	if r1 < r2 {
		return -1
	} else if r1 > r2 {
		return 1
	}
	if s1 < s2 {
		return -1
	} else if s1 > s2 {
		return 1
	}
	return 0
}
