package state

import (
	"bytes"
	"fmt"
	"os"
	"time"

	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	tmtime "github.com/gnolang/gno/tm2/pkg/bft/types/time"
	typesver "github.com/gnolang/gno/tm2/pkg/bft/types/version"
	tmver "github.com/gnolang/gno/tm2/pkg/bft/version"
	"github.com/gnolang/gno/tm2/pkg/crypto"
)

// database keys
var (
	stateKey = []byte("stateKey")
)

// -----------------------------------------------------------------------------

// State is a short description of the latest committed block of the Tendermint consensus.
// It keeps all information necessary to validate new blocks,
// including the last validator set and the consensus params.
// All fields are exposed so the struct can be easily serialized,
// but none of them should be mutated directly.
// Instead, use state.Copy() or state.NextState(...).
// NOTE: not goroutine-safe.
type State struct {
	SoftwareVersion string
	BlockVersion    string
	AppVersion      string

	// immutable
	ChainID string

	// InitialHeight is the height of the first block produced by this chain.
	// Defaults to 1 (set by MakeGenesisState if GenesisDoc.InitialHeight is 0);
	// >1 means a hardfork chain produced via genesis replay. Set once at
	// MakeGenesisState and never mutated. Persisted with the rest of State.
	InitialHeight int64

	// LastBlockHeight=0 at genesis (ie. block(H=0) does not exist)
	LastBlockHeight  int64
	LastBlockTotalTx int64
	LastBlockID      types.BlockID
	LastBlockTime    time.Time

	// LastValidators is used to validate block.LastCommit.
	// Validators are persisted to the database separately every time they change,
	// so we can query for historical validator sets.
	// Note that if s.LastBlockHeight causes a valset change,
	// we set s.LastHeightValidatorsChanged = s.LastBlockHeight + 1 + 1
	// Extra +1 due to nextValSet delay.
	NextValidators              *types.ValidatorSet
	Validators                  *types.ValidatorSet
	LastValidators              *types.ValidatorSet
	LastHeightValidatorsChanged int64

	// Consensus parameters used for validating blocks.
	// Changes returned by EndBlock and updated after Commit.
	ConsensusParams                  abci.ConsensusParams
	LastHeightConsensusParamsChanged int64

	// Merkle root of the results from executing prev block
	LastResultsHash []byte

	// the latest AppHash we've received from calling abci.Commit()
	AppHash []byte
}

// Copy makes a copy of the State for mutating.
func (state State) Copy() State {
	// Make a faithful copy.
	return State{
		SoftwareVersion: state.SoftwareVersion,
		BlockVersion:    state.BlockVersion,
		AppVersion:      state.AppVersion,

		ChainID: state.ChainID,

		InitialHeight: state.InitialHeight,

		LastBlockHeight:  state.LastBlockHeight,
		LastBlockTotalTx: state.LastBlockTotalTx,
		LastBlockID:      state.LastBlockID,
		LastBlockTime:    state.LastBlockTime,

		NextValidators:              state.NextValidators.Copy(),
		Validators:                  state.Validators.Copy(),
		LastValidators:              state.LastValidators.Copy(),
		LastHeightValidatorsChanged: state.LastHeightValidatorsChanged,

		ConsensusParams:                  state.ConsensusParams,
		LastHeightConsensusParamsChanged: state.LastHeightConsensusParamsChanged,

		AppHash: state.AppHash,

		LastResultsHash: state.LastResultsHash,
	}
}

// Equals returns true if the States are identical.
func (state State) Equals(state2 State) bool {
	sbz, s2bz := state.Bytes(), state2.Bytes()
	return bytes.Equal(sbz, s2bz)
}

// Bytes serializes the State using go-amino.
func (state State) Bytes() []byte {
	return amino.MustMarshal(state)
}

// IsEmpty returns true if the State is equal to the empty State.
func (state State) IsEmpty() bool {
	return state.Validators == nil // XXX can't compare to Empty
}

// ------------------------------------------------------------------------
// Create a block from the latest state

// MakeBlock builds a block from the current state with the given txs and commit.
// Note it also takes a proposerAddress because the state does not
// track rounds, and hence does not know the correct proposer. TODO: fix this!
func (state State) MakeBlock(
	height int64,
	txs []types.Tx,
	commit *types.Commit,
	proposerAddress crypto.Address,
) (*types.Block, *types.PartSet) {
	if height < state.InitialHeight {
		panic(fmt.Sprintf("MakeBlock: height %d < state.InitialHeight %d", height, state.InitialHeight))
	}
	// Build base block with block data.
	block := types.MakeBlock(height, txs, commit)
	if state.ConsensusParams.Block.CommitOutsideBody {
		block.LastCommitRef = types.NewCommitRef(commit)
	}

	// Set time. The genesis block (height == state.InitialHeight) uses the
	// genesis time; later blocks use the median time of the previous round's
	// commit.
	var timestamp time.Time
	if height == state.InitialHeight {
		timestamp = state.LastBlockTime // genesis time
	} else {
		timestamp = MedianTime(commit, state.LastValidators)
	}

	// Fill rest of header with state data.
	block.Header.Populate(
		state.ChainID,
		timestamp, state.LastBlockID, state.LastBlockTotalTx+block.NumTxs,
		state.AppVersion,
		state.Validators.Hash(), state.NextValidators.Hash(),
		state.ConsensusParams.Hash(), state.AppHash, state.LastResultsHash,
		proposerAddress,
	)

	return block, block.MakePartSet(types.BlockPartSizeBytes)
}

// MedianTime computes a median time for a given Commit (based on Timestamp field of votes messages) and the
// corresponding validator set. The computed time is always between timestamps of
// the votes sent by honest processes, i.e., a faulty processes can not arbitrarily increase or decrease the
// computed value.
func MedianTime(commit *types.Commit, validators *types.ValidatorSet) time.Time {
	weightedTimes := make([]*tmtime.WeightedTime, len(commit.Precommits))
	totalVotingPower := int64(0)

	for i, vote := range commit.Precommits {
		if vote == nil {
			continue
		}
		// Weight by position, not vote.ValidatorIndex: VerifyCommit checked
		// position i's signature, and the canonical vote excludes that field.
		_, validator := validators.GetByIndex(i)
		if validator == nil {
			// More precommits than validators. ValidateBlock rejects that
			// before it gets here; MakeBlock does not check it at all.
			continue
		}
		totalVotingPower += validator.VotingPower
		weightedTimes[i] = tmtime.NewWeightedTime(vote.Timestamp, validator.VotingPower)
	}

	return tmtime.WeightedMedian(weightedTimes, totalVotingPower)
}

// ------------------------------------------------------------------------
// Genesis

// MakeGenesisStateFromFile reads and unmarshals state from the given
// file.
//
// Used during replay and in tests.
func MakeGenesisStateFromFile(genDocFile string) (State, error) {
	genDoc, err := MakeGenesisDocFromFile(genDocFile)
	if err != nil {
		return State{}, err
	}
	return MakeGenesisState(genDoc)
}

// MakeGenesisDocFromFile reads and unmarshals genesis doc from the given file.
// XXX duplicated in bft/types/genesis.go, remove this.
func MakeGenesisDocFromFile(genDocFile string) (*types.GenesisDoc, error) {
	genDocJSON, err := os.ReadFile(genDocFile)
	if err != nil {
		return nil, fmt.Errorf("couldn't read GenesisDoc file: %w", err)
	}
	genDoc, err := types.GenesisDocFromJSON(genDocJSON)
	if err != nil {
		return nil, fmt.Errorf("error reading GenesisDoc: %w", err)
	}
	return genDoc, nil
}

// MakeGenesisState creates state from types.GenesisDoc.
func MakeGenesisState(genDoc *types.GenesisDoc) (State, error) {
	err := genDoc.ValidateAndComplete()
	if err != nil {
		return State{}, fmt.Errorf("error in genesis file: %w", err)
	}

	var validatorSet, nextValidatorSet *types.ValidatorSet
	if genDoc.Validators == nil {
		validatorSet = types.NewValidatorSet(nil)
		nextValidatorSet = types.NewValidatorSet(nil)
	} else {
		validators := make([]*types.Validator, len(genDoc.Validators))
		for i, val := range genDoc.Validators {
			validators[i] = types.NewValidator(val.PubKey, val.Power)
		}
		validatorSet = types.NewValidatorSet(validators)
		nextValidatorSet = types.NewValidatorSet(validators).CopyIncrementProposerPriority(1)
	}

	initialHeight := genDoc.InitialHeight
	if initialHeight == 0 {
		initialHeight = 1
	}

	// LastBlockHeight is set so that nextHeight (= LastBlockHeight+1) equals
	// InitialHeight: the first block produced by this chain. For standard
	// chains (InitialHeight==1) this evaluates to 0, byte-identical to
	// pre-PR. For hardfork chains (InitialHeight>1) it is InitialHeight-1
	// — the "post-handshake" shape, set here so saveState's first-block
	// branch fires correctly even on the very first SaveState in
	// LoadStateFromDBOrGenesisDoc.
	lastBlockHeight := initialHeight - 1

	return State{
		SoftwareVersion: tmver.Version,
		BlockVersion:    typesver.BlockVersion,
		AppVersion:      "", // gets set by Handshaker after RequestInfo..
		ChainID:         genDoc.ChainID,

		InitialHeight:   initialHeight,
		LastBlockHeight: lastBlockHeight,
		LastBlockID:     types.BlockID{},
		LastBlockTime:   genDoc.GenesisTime,

		NextValidators: nextValidatorSet,
		Validators:     validatorSet,
		LastValidators: types.NewValidatorSet(nil),
		// For hardfork chains (InitialHeight > 1), genesis validator/params
		// are persisted at changeHeight == InitialHeight by saveState's
		// first-block branch. Hardcoding 1 here would point loadValidatorsInfo /
		// loadConsensusParamsInfo lookups at a phantom height with no entry.
		LastHeightValidatorsChanged: initialHeight,

		ConsensusParams:                  genDoc.ConsensusParams,
		LastHeightConsensusParamsChanged: initialHeight,

		AppHash: genDoc.AppHash,
	}, nil
}
