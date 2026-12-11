package state_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/async"
	"github.com/gnolang/gno/tm2/pkg/bft/abci/example/kvstore"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/bft/appconn"
	"github.com/gnolang/gno/tm2/pkg/bft/mempool/mock"
	"github.com/gnolang/gno/tm2/pkg/bft/proxy"
	sm "github.com/gnolang/gno/tm2/pkg/bft/state"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	tmtime "github.com/gnolang/gno/tm2/pkg/bft/types/time"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	dbm "github.com/gnolang/gno/tm2/pkg/db"
	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/events"
	"github.com/gnolang/gno/tm2/pkg/log"
)

var (
	chainID      = "execution_chain"
	testPartSize = 65536
	nTxsPerBlock = 10
)

func TestApplyBlock(t *testing.T) {
	t.Parallel()

	cc := proxy.NewLocalClientCreator(kvstore.NewKVStoreApplication())
	proxyApp := appconn.NewAppConns(cc)
	err := proxyApp.Start()
	require.Nil(t, err)
	defer proxyApp.Stop()

	state, stateDB, _ := makeState(1, 1)

	blockExec := sm.NewBlockExecutor(stateDB, log.NewTestingLogger(t), proxyApp.Consensus(), mock.Mempool{})
	evsw := events.NewEventSwitch()
	blockExec.SetEventSwitch(evsw)

	block := makeBlock(state, 1)
	blockID := types.BlockID{Hash: block.Hash(), PartsHeader: block.MakePartSet(testPartSize).Header()}

	state, err = blockExec.ApplyBlock(state, blockID, block)
	require.Nil(t, err)

	// TODO check state and mempool
	_ = state
}

// TestApplyBlockFlushesABCIResponsesBeforeAppCommit pins that the responses for
// a height are on disk by the time the application commits that height.
func TestApplyBlockFlushesABCIResponsesBeforeAppCommit(t *testing.T) {
	t.Parallel()

	state, _, _ := makeState(1, 1)
	stateDB := newUnsyncedWriteDB()
	sm.SaveState(stateDB, state)

	var atAppCommit dbm.DB
	app := &commitHookApp{onCommit: func() { atAppCommit = stateDB.Durable() }}
	proxyApp := appconn.NewAppConns(proxy.NewLocalClientCreator(app))
	require.NoError(t, proxyApp.Start())
	defer proxyApp.Stop()

	blockExec := sm.NewBlockExecutor(stateDB, log.NewTestingLogger(t), proxyApp.Consensus(), mock.Mempool{})
	blockExec.SetEventSwitch(events.NewEventSwitch())

	block := makeBlock(state, 1)
	require.NotEmpty(t, block.Txs)
	blockID := types.BlockID{Hash: block.Hash(), PartsHeader: block.MakePartSet(testPartSize).Header()}
	_, err := blockExec.ApplyBlock(state, blockID, block)
	require.NoError(t, err)
	require.NotNil(t, atAppCommit)

	// The state for the block is saved after the commit, so the snapshot was
	// taken inside the window the responses have to cover.
	require.Equal(t, block.Height-1, sm.LoadState(atAppCommit).LastBlockHeight)

	loaded, err := sm.LoadABCIResponses(atAppCommit, block.Height)
	require.NoError(t, err)
	require.Len(t, loaded.DeliverTxs, len(block.Txs))
	assert.Equal(t, []byte(block.Txs[0]), loaded.DeliverTxs[0].Data)
}

// TestApplyBlockAbortsBeforeAppCommitOnResponsesWriteError pins that a failed
// write of the crash-recovery record stops the block before the application
// commits it: committing anyway would leave the app ahead of a record that was
// never stored, the exact skew the record exists to cover.
func TestApplyBlockAbortsBeforeAppCommitOnResponsesWriteError(t *testing.T) {
	t.Parallel()

	state, _, _ := makeState(1, 1)
	writeErr := errors.New("injected responses write failure")
	stateDB := &failingWriteDB{
		DB:      memdb.NewMemDB(),
		failKey: sm.CalcABCIResponsesKey(1),
		failErr: writeErr,
	}
	sm.SaveState(stateDB, state)

	committed := false
	app := &commitHookApp{onCommit: func() { committed = true }}
	proxyApp := appconn.NewAppConns(proxy.NewLocalClientCreator(app))
	require.NoError(t, proxyApp.Start())
	defer proxyApp.Stop()

	blockExec := sm.NewBlockExecutor(stateDB, log.NewTestingLogger(t), proxyApp.Consensus(), mock.Mempool{})
	blockExec.SetEventSwitch(events.NewEventSwitch())

	block := makeBlock(state, 1)
	blockID := types.BlockID{Hash: block.Hash(), PartsHeader: block.MakePartSet(testPartSize).Header()}
	_, err := blockExec.ApplyBlock(state, blockID, block)

	require.ErrorIs(t, err, writeErr)
	assert.False(t, committed, "the application committed a height whose recovery record was never stored")
}

// TestBeginBlockValidators ensures we send absent validators list.
func TestBeginBlockValidators(t *testing.T) {
	t.Parallel()

	app := &testApp{}
	cc := proxy.NewLocalClientCreator(app)
	proxyApp := appconn.NewAppConns(cc)
	err := proxyApp.Start()
	require.Nil(t, err)
	defer proxyApp.Stop()

	state, stateDB, _ := makeState(2, 2)

	prevHash := state.LastBlockID.Hash
	prevParts := types.PartSetHeader{}
	prevBlockID := types.BlockID{Hash: prevHash, PartsHeader: prevParts}

	now := tmtime.Now()
	commitSig0 := (&types.Vote{ValidatorIndex: 0, Timestamp: now, Type: types.PrecommitType}).CommitSig()
	commitSig1 := (&types.Vote{ValidatorIndex: 1, Timestamp: now}).CommitSig()

	testCases := []struct {
		desc                     string
		lastCommitPrecommits     []*types.CommitSig
		expectedAbsentValidators []int
	}{
		{"none absent", []*types.CommitSig{commitSig0, commitSig1}, []int{}},
		{"one absent", []*types.CommitSig{commitSig0, nil}, []int{1}},
		{"multiple absent", []*types.CommitSig{nil, nil}, []int{0, 1}},
	}

	for _, tc := range testCases {
		lastCommit := types.NewCommit(prevBlockID, tc.lastCommitPrecommits)

		// block for height 2
		block, _ := state.MakeBlock(2, makeTxs(2), lastCommit, state.Validators.GetProposer().Address)

		_, err = sm.ExecCommitBlock(proxyApp.Consensus(), block, state, log.NewTestingLogger(t), stateDB)
		require.Nil(t, err, tc.desc)

		// -> app receives a list of validators with a bool indicating if they signed
		ctr := 0
		for i, v := range app.CommitVotes {
			if ctr < len(tc.expectedAbsentValidators) &&
				tc.expectedAbsentValidators[ctr] == i {
				assert.False(t, v.SignedLastBlock)
				ctr++
			} else {
				assert.True(t, v.SignedLastBlock)
			}
		}
	}
}

func TestValidateValidatorUpdates(t *testing.T) {
	t.Parallel()

	pubkey1 := ed25519.GenPrivKey().PubKey()
	pubkey2 := ed25519.GenPrivKey().PubKey()

	secpKey := secp256k1.GenPrivKey().PubKey()

	smallOrderKey := ed25519.PubKeyEd25519{1}
	invalidKey := secp256k1.PubKeySecp256k1{2}
	secpParams := abci.ValidatorParams{PubKeyTypeURLs: []string{amino.GetTypeURL(invalidKey)}}

	defaultValidatorParams := abci.ValidatorParams{PubKeyTypeURLs: []string{amino.GetTypeURL(ed25519.PubKeyEd25519{})}}

	testCases := []struct {
		name string

		abciUpdates     []abci.ValidatorUpdate
		validatorParams abci.ValidatorParams

		shouldErr bool
	}{
		{
			"adding a validator is OK",

			[]abci.ValidatorUpdate{{PubKey: (pubkey2), Power: 20}},
			defaultValidatorParams,

			false,
		},
		{
			"updating a validator is OK",

			[]abci.ValidatorUpdate{{PubKey: (pubkey1), Power: 20}},
			defaultValidatorParams,

			false,
		},
		{
			"removing a validator is OK",

			[]abci.ValidatorUpdate{{PubKey: (pubkey2), Power: 0}},
			defaultValidatorParams,

			false,
		},
		{
			"adding a validator with negative power results in error",

			[]abci.ValidatorUpdate{{PubKey: (pubkey2), Power: -100}},
			defaultValidatorParams,

			true,
		},
		{
			"adding a validator with pubkey thats not in validator params results in error",

			[]abci.ValidatorUpdate{{PubKey: (secpKey), Power: -100}},
			defaultValidatorParams,

			true,
		},
		{
			"adding a validator with a small-order ed25519 pubkey results in error",

			[]abci.ValidatorUpdate{{PubKey: smallOrderKey, Power: 20}},
			defaultValidatorParams,

			true,
		},
		{
			"removing a validator with a small-order ed25519 pubkey is OK",

			[]abci.ValidatorUpdate{{PubKey: smallOrderKey, Power: 0}},
			defaultValidatorParams,

			false,
		},
		{
			"adding a validator with an invalid secp256k1 pubkey results in error",

			[]abci.ValidatorUpdate{{PubKey: invalidKey, Power: 20}},
			secpParams,

			true,
		},
		{
			"removing a validator with an invalid secp256k1 pubkey is OK",

			[]abci.ValidatorUpdate{{PubKey: invalidKey, Power: 0}},
			secpParams,

			false,
		},
	}

	require.ErrorContains(t, sm.ValidateValidatorUpdates([]abci.ValidatorUpdate{{PubKey: invalidKey, Power: 1}}, secpParams), invalidKey.Address().String())

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := sm.ValidateValidatorUpdates(tc.abciUpdates, tc.validatorParams)
			if tc.shouldErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestUpdateValidators(t *testing.T) {
	t.Parallel()

	pubkey1 := ed25519.GenPrivKey().PubKey()
	val1 := types.NewValidator(pubkey1, 10)
	pubkey2 := ed25519.GenPrivKey().PubKey()
	val2 := types.NewValidator(pubkey2, 20)

	testCases := []struct {
		name string

		currentSet  *types.ValidatorSet
		abciUpdates []abci.ValidatorUpdate

		resultingSet *types.ValidatorSet
		shouldErr    bool
	}{
		{
			"adding a validator is OK",

			types.NewValidatorSet([]*types.Validator{val1}),
			[]abci.ValidatorUpdate{{PubKey: (pubkey2), Power: 20}},

			types.NewValidatorSet([]*types.Validator{val1, val2}),
			false,
		},
		{
			"updating a validator is OK",

			types.NewValidatorSet([]*types.Validator{val1}),
			[]abci.ValidatorUpdate{{PubKey: (pubkey1), Power: 20}},

			types.NewValidatorSet([]*types.Validator{types.NewValidator(pubkey1, 20)}),
			false,
		},
		{
			"removing a validator is OK",

			types.NewValidatorSet([]*types.Validator{val1, val2}),
			[]abci.ValidatorUpdate{{PubKey: (pubkey2), Power: 0}},

			types.NewValidatorSet([]*types.Validator{val1}),
			false,
		},
		{
			"removing a non-existing validator results in error",

			types.NewValidatorSet([]*types.Validator{val1}),
			[]abci.ValidatorUpdate{{PubKey: (pubkey2), Power: 0}},

			types.NewValidatorSet([]*types.Validator{val1}),
			true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := tc.currentSet.UpdateWithABCIValidatorUpdates(tc.abciUpdates)
			if tc.shouldErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				require.Equal(t, tc.resultingSet.Size(), tc.currentSet.Size())

				assert.Equal(t, tc.resultingSet.TotalVotingPower(), tc.currentSet.TotalVotingPower())

				assert.Equal(t, tc.resultingSet.Validators[0].Address, tc.currentSet.Validators[0].Address)
				if tc.resultingSet.Size() > 1 {
					assert.Equal(t, tc.resultingSet.Validators[1].Address, tc.currentSet.Validators[1].Address)
				}
			}
		})
	}
}

// TestEndBlockValidatorUpdates ensures we update validator set and send an event.
func TestEndBlockValidatorUpdates(t *testing.T) {
	t.Parallel()

	app := &testApp{}
	cc := proxy.NewLocalClientCreator(app)
	proxyApp := appconn.NewAppConns(cc)
	err := proxyApp.Start()
	require.Nil(t, err)
	defer proxyApp.Stop()

	state, stateDB, _ := makeState(1, 1)

	blockExec := sm.NewBlockExecutor(stateDB, log.NewTestingLogger(t), proxyApp.Consensus(), mock.Mempool{})

	evsw := events.NewEventSwitch()
	err = evsw.Start()
	require.NoError(t, err)
	defer evsw.Stop()
	blockExec.SetEventSwitch(evsw)

	updatesSub := events.Subscribe(evsw, "TestEndBlockValidatorUpdates")
	require.NoError(t, err)

	block := makeBlock(state, 1)
	blockID := types.BlockID{Hash: block.Hash(), PartsHeader: block.MakePartSet(testPartSize).Header()}

	pubkey := ed25519.GenPrivKey().PubKey()
	app.ValidatorUpdates = []abci.ValidatorUpdate{
		{PubKey: (pubkey), Power: 10},
	}

	// Run in goroutine.
	done := async.Routine(func() {
		state, err := blockExec.ApplyBlock(state, blockID, block)
		require.Nil(t, err)

		// test new validator was added to NextValidators
		if assert.Equal(t, state.Validators.Size()+1, state.NextValidators.Size()) {
			idx, _ := state.NextValidators.GetByAddress(pubkey.Address())
			if idx < 0 {
				t.Fatalf("can't find address %v in the set %v", pubkey.Address(), state.NextValidators)
			}
		}
	})

	// test we threw an event
LOOP:
	for {
		select {
		case msg := <-updatesSub:
			switch event := msg.(type) {
			case types.EventValidatorSetUpdates:
				if assert.NotEmpty(t, event.ValidatorUpdates) {
					assert.Equal(t, pubkey, event.ValidatorUpdates[0].PubKey)
					assert.EqualValues(t, 10, event.ValidatorUpdates[0].Power)
					break LOOP
				}
			}
		case <-time.After(1 * time.Second):
			t.Fatal("Did not receive EventValidatorSetUpdates within 1 sec.")
		}
	}

	<-done
}

// TestEndBlockValidatorUpdatesResultingInEmptySet checks that processing validator updates that
// would result in empty set causes no panic, an error is raised and NextValidators is not updated
func TestEndBlockValidatorUpdatesResultingInEmptySet(t *testing.T) {
	t.Parallel()

	app := &testApp{}
	cc := proxy.NewLocalClientCreator(app)
	proxyApp := appconn.NewAppConns(cc)
	err := proxyApp.Start()
	require.Nil(t, err)
	defer proxyApp.Stop()

	state, stateDB, _ := makeState(1, 1)
	blockExec := sm.NewBlockExecutor(stateDB, log.NewTestingLogger(t), proxyApp.Consensus(), mock.Mempool{})

	block := makeBlock(state, 1)
	blockID := types.BlockID{Hash: block.Hash(), PartsHeader: block.MakePartSet(testPartSize).Header()}

	// Remove the only validator
	app.ValidatorUpdates = []abci.ValidatorUpdate{
		{PubKey: (state.Validators.Validators[0].PubKey), Power: 0},
	}

	assert.NotPanics(t, func() { state, err = blockExec.ApplyBlock(state, blockID, block) })
	assert.NotNil(t, err)
	assert.NotEmpty(t, state.NextValidators.Validators)
}

// TestGetBeginBlockLastCommitInfo_InitialHeight verifies that
// getBeginBlockLastCommitInfo does not panic when the chain starts at
// InitialHeight > 1.  In that case the genesis block (e.g. height 100) has
// an empty LastBlockID (no real previous block) and the stateDB contains no
// validator-set entry for height 99 — because the chain never had a block at
// that height.
func TestGetBeginBlockLastCommitInfo_InitialHeight(t *testing.T) {
	t.Parallel()

	const initialHeight = int64(100)

	// Build a genesis block at initialHeight with zero LastBlockID (no prev block).
	state, stateDB, _ := makeState(1, 1)
	state.InitialHeight = initialHeight
	state.LastBlockHeight = initialHeight - 1

	emptyCommit := types.NewCommit(types.BlockID{}, nil)
	block, _ := state.MakeBlock(initialHeight, nil, emptyCommit, state.Validators.GetProposer().Address)

	// The stateDB has no validator set saved at height initialHeight-1
	// because the chain never produced blocks before initialHeight.
	// Before the fix this panics with "Could not find validator set for height #99".
	assert.NotPanics(t, func() {
		info := sm.GetBeginBlockLastCommitInfo(block, state, stateDB)
		// Genesis block: no votes
		assert.Empty(t, info.Votes)
	})
}

// TestGetBeginBlockLastCommitInfo_LastValidators verifies that the validators
// a block's LastCommit is attributed to are taken from state.LastValidators,
// with nothing loaded from the stateDB, when state is the state the block
// builds on, and are loaded from the stateDB otherwise (ExecCommitBlock
// replays the blocks the app is missing against the latest state), and that
// both give the same votes.
func TestGetBeginBlockLastCommitInfo_LastValidators(t *testing.T) {
	t.Parallel()

	const height = int64(5)
	state, stateDB, _ := makeState(3, int(height))

	now := tmtime.Now()
	precommits := []*types.CommitSig{
		(&types.Vote{ValidatorIndex: 0, Timestamp: now, Type: types.PrecommitType}).CommitSig(),
		nil,
		(&types.Vote{ValidatorIndex: 2, Timestamp: now, Type: types.PrecommitType}).CommitSig(),
	}
	lastCommit := types.NewCommit(state.LastBlockID, precommits)
	block, _ := state.MakeBlock(height, makeTxs(height), lastCommit, state.Validators.GetProposer().Address)

	// The votes the app must see: the validators of height-1 as stored, in
	// order, each flagged by whether its precommit is present.
	stored, err := sm.LoadValidators(stateDB, height-1)
	require.NoError(t, err)
	expected := make([]abci.VoteInfo, 0, stored.Size())
	for i, val := range stored.Validators {
		expected = append(expected, abci.VoteInfo{
			Address:         val.Address,
			Power:           val.VotingPower,
			SignedLastBlock: precommits[i] != nil,
		})
	}

	// A state the block does not build on, as ExecCommitBlock hands one to a
	// block it replays: a later height, with other validators behind it. The
	// stored validators are used, not its LastValidators.
	stale := state.Copy()
	stale.LastBlockHeight = height
	stale.LastValidators = genValSet(3)
	assert.Equal(t, expected, sm.GetBeginBlockLastCommitInfo(block, stale, stateDB).Votes)

	// The state the block builds on: the same votes, and no load — with the
	// stored validators gone, a load could only panic.
	require.NoError(t, stateDB.Delete(sm.CalcValidatorsKey(height-1)))
	// Only LastValidators can give these votes.
	state.Validators = genValSet(3)
	state.NextValidators = genValSet(3)
	require.NotPanics(t, func() {
		assert.Equal(t, expected, sm.GetBeginBlockLastCommitInfo(block, state, stateDB).Votes)
	})
	assert.Panics(t, func() { sm.GetBeginBlockLastCommitInfo(block, stale, stateDB) })
}
