package blockchain

import (
	"context"
	"log/slog"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/bft/appconn"
	cfg "github.com/gnolang/gno/tm2/pkg/bft/config"
	"github.com/gnolang/gno/tm2/pkg/bft/mempool/mock"
	"github.com/gnolang/gno/tm2/pkg/bft/proxy"
	sm "github.com/gnolang/gno/tm2/pkg/bft/state"
	"github.com/gnolang/gno/tm2/pkg/bft/store"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	tmtime "github.com/gnolang/gno/tm2/pkg/bft/types/time"
	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/errors"
	p2pTesting "github.com/gnolang/gno/tm2/pkg/internal/p2p"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/p2p"
	p2pTypes "github.com/gnolang/gno/tm2/pkg/p2p/types"
	"github.com/gnolang/gno/tm2/pkg/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var config *cfg.Config

func randGenesisDoc(numValidators int, randPower bool, minPower int64) (*types.GenesisDoc, []types.PrivValidator) {
	validators := make([]types.GenesisValidator, numValidators)
	privValidators := make([]types.PrivValidator, numValidators)
	for i := range numValidators {
		val, privVal := types.RandValidator(randPower, minPower)
		validators[i] = types.GenesisValidator{
			PubKey: val.PubKey,
			Power:  val.VotingPower,
		}
		privValidators[i] = privVal
	}
	sort.Sort(types.PrivValidatorsByAddress(privValidators))

	return &types.GenesisDoc{
		GenesisTime: tmtime.Now(),
		ChainID:     config.ChainID(),
		Validators:  validators,
	}, privValidators
}

type BlockchainReactorPair struct {
	reactor *BlockchainReactor
	app     appconn.AppConns
}

func newBlockchainReactor(logger *slog.Logger, genDoc *types.GenesisDoc, privVals []types.PrivValidator, maxBlockHeight int64) BlockchainReactorPair {
	return newBlockchainReactorWithTxs(logger, genDoc, privVals, maxBlockHeight, makeTxs)
}

// newBlockchainReactorWithTxs is newBlockchainReactor with the txs of each
// block supplied by makeTxs.
func newBlockchainReactorWithTxs(logger *slog.Logger, genDoc *types.GenesisDoc, privVals []types.PrivValidator, maxBlockHeight int64, makeTxs func(height int64) []types.Tx) BlockchainReactorPair {
	if len(privVals) != 1 {
		panic("only support one validator")
	}

	app := &testApp{}
	cc := proxy.NewLocalClientCreator(app)
	proxyApp := appconn.NewAppConns(cc)
	err := proxyApp.Start()
	if err != nil {
		panic(errors.Wrap(err, "error start app"))
	}

	blockDB := memdb.NewMemDB()
	stateDB := memdb.NewMemDB()
	blockStore := store.NewBlockStore(blockDB)

	state, err := sm.LoadStateFromDBOrGenesisDoc(stateDB, genDoc)
	if err != nil {
		panic(errors.Wrap(err, "error constructing state from genesis file"))
	}

	// Make the BlockchainReactor itself.
	// NOTE we have to create and commit the blocks first because
	// pool.height is determined from the store.
	fastSync := true
	db := memdb.NewMemDB()
	blockExec := sm.NewBlockExecutor(db, logger, proxyApp.Consensus(), mock.Mempool{})
	sm.SaveState(db, state)

	// let's add some blocks in
	for blockHeight := int64(1); blockHeight <= maxBlockHeight; blockHeight++ {
		lastCommit := types.NewCommit(types.BlockID{}, nil)
		if blockHeight > 1 {
			lastBlockMeta := blockStore.LoadBlockMeta(blockHeight - 1)
			lastBlock := blockStore.LoadBlock(blockHeight - 1)

			vote, err := types.MakeVote(lastBlock.Header.Height, lastBlockMeta.BlockID, state.Validators, privVals[0], lastBlock.Header.ChainID)
			if err != nil {
				panic(err)
			}
			voteCommitSig := vote.CommitSig()
			lastCommit = types.NewCommit(lastBlockMeta.BlockID, []*types.CommitSig{voteCommitSig})
		}

		thisBlock, _ := state.MakeBlock(blockHeight, makeTxs(blockHeight), lastCommit, state.Validators.GetProposer().Address)

		thisParts := thisBlock.MakePartSet(types.BlockPartSizeBytes)
		blockID := types.BlockID{Hash: thisBlock.Hash(), PartsHeader: thisParts.Header()}

		state, err = blockExec.ApplyBlock(state, blockID, thisBlock)
		if err != nil {
			panic(errors.Wrap(err, "error apply block"))
		}

		blockStore.SaveBlock(thisBlock, thisParts, lastCommit)
	}

	bcReactor := NewBlockchainReactor(state.Copy(), blockExec, blockStore, fastSync, nil)
	bcReactor.SetLogger(logger.With("module", "blockchain"))

	return BlockchainReactorPair{bcReactor, proxyApp}
}

func TestNoBlockResponse(t *testing.T) {
	t.Parallel()

	config, _ = cfg.ResetTestRoot("blockchain_reactor_test")
	defer os.RemoveAll(config.RootDir)
	genDoc, privVals := randGenesisDoc(1, false, 30)

	maxBlockHeight := int64(65)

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

	testingCfg := p2pTesting.TestingConfig{
		Count:         2,
		P2PCfg:        config.P2P,
		SwitchOptions: options,
		Channels:      []byte{BlockchainChannel},
	}

	p2pTesting.MakeConnectedPeers(t, ctx, testingCfg)

	defer func() {
		for _, r := range reactorPairs {
			r.reactor.Stop()
			r.app.Stop()
		}
	}()

	tests := []struct {
		height   int64
		existent bool
	}{
		{maxBlockHeight + 2, false},
		{10, true},
		{1, true},
		{100, false},
	}

	require.Eventually(t, reactorPairs[1].reactor.pool.IsCaughtUp,
		30*time.Second, 10*time.Millisecond, "the syncing node did not catch up")

	assert.Equal(t, maxBlockHeight, reactorPairs[0].reactor.store.Height())

	for _, tt := range tests {
		block := reactorPairs[1].reactor.store.LoadBlock(tt.height)
		if tt.existent {
			assert.True(t, block != nil)
		} else {
			assert.True(t, block == nil)
		}
	}
}

// startBigBlockSync starts a node holding maxBlockHeight blocks of two txSize
// txs each and a node with none, runs beforeConnect, when set, on the second,
// and connects the two, which then sync. It returns both reactors.
func startBigBlockSync(t *testing.T, testName string, maxBlockHeight int64, txSize int, beforeConnect func(syncer *BlockchainReactor)) (source, syncer *BlockchainReactor) {
	t.Helper()

	config, _ = cfg.ResetTestRoot(testName)
	rootDir := config.RootDir
	t.Cleanup(func() { os.RemoveAll(rootDir) })
	genDoc, privVals := randGenesisDoc(1, false, 30)

	bigTxs := func(height int64) (txs []types.Tx) {
		for i := range 2 {
			tx := make([]byte, txSize)
			tx[0], tx[1], tx[2] = byte(height), byte(height>>8), byte(i)
			txs = append(txs, tx)
		}
		return txs
	}

	var (
		reactorPairs = make([]BlockchainReactorPair, 2)
		options      = make(map[int][]p2p.SwitchOption)
	)
	for i := range reactorPairs {
		height := int64(0)
		if i == 0 {
			height = maxBlockHeight
		}
		reactorPairs[i] = newBlockchainReactorWithTxs(log.NewNoopLogger(), genDoc, privVals, height, bigTxs)
		options[i] = []p2p.SwitchOption{
			p2p.WithReactor("BLOCKCHAIN", reactorPairs[i].reactor),
		}
	}
	t.Cleanup(func() {
		for _, r := range reactorPairs {
			r.reactor.Stop()
			r.app.Stop()
		}
	})
	source, syncer = reactorPairs[0].reactor, reactorPairs[1].reactor
	if beforeConnect != nil {
		beforeConnect(syncer)
	}

	ctx, cancelFn := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancelFn)
	p2pTesting.MakeConnectedPeers(t, ctx, p2pTesting.TestingConfig{
		Count:         2,
		P2PCfg:        config.P2P,
		SwitchOptions: options,
		Channels:      []byte{BlockchainChannel},
	})
	return source, syncer
}

// TestFastSyncBlocksLargerThanSendBudgetShare checks that a node keeps
// answering a syncing peer whose requests in flight need more than the
// connection's send budget. Dropping the responses that do not fit would
// stall the sync.
func TestFastSyncBlocksLargerThanSendBudgetShare(t *testing.T) {
	t.Parallel()

	const (
		maxBlockHeight = int64(25)
		txSize         = 750_000 // two per block, under the 2MB MaxDataBytes default
	)
	_, syncer := startBigBlockSync(t, "blockchain_reactor_send_budget_test", maxBlockHeight, txSize, nil)

	// The pool applies a block once it holds the next one, so the last
	// block stays unapplied.
	assert.Eventually(t, func() bool {
		return syncer.store.Height() >= maxBlockHeight-1
	}, 30*time.Second, 50*time.Millisecond, "sync stalled")
}

// TestBadBlockStopsOnlyItsSenders has peers that stay connected send blocks of
// another chain, and checks that the failed validation stops only the peer
// that sent a wrong block, never the sender of the pair's other block or a peer
// asked after.
func TestBadBlockStopsOnlyItsSenders(t *testing.T) {
	const tip = 8
	for _, tt := range []struct {
		name                string
		oneSender           bool // the first sender is asked for both heights; otherwise a second sender is asked for height 2
		firstBad, secondBad bool // whether the block at height 1, or at height 2, comes from the wrong chain
	}{
		{"one peer sent both", true, true, true},
		{"a peer sent each", false, true, true},
		{"a good block, then a bad one", false, false, true},
		{"a bad block, then a good one", false, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			config, _ = cfg.ResetTestRoot("blockchain_reactor_test")
			defer os.RemoveAll(config.RootDir)
			genDoc, privVals := randGenesisDoc(1, false, 30)
			wrongGenDoc, wrongPrivVals := randGenesisDoc(1, false, 30)

			node := newBlockchainReactor(log.NewNoopLogger(), genDoc, privVals, 0)
			// The pool counts itself caught up between the two senders' claims,
			// and again with block tip-1 still to sync, so a switch to consensus
			// there would stop it mid-test.
			node.reactor.switchToConsensusInterval = time.Hour
			chain := newBlockchainReactor(log.NewNoopLogger(), genDoc, privVals, tip)
			wrongChain := newBlockchainReactor(log.NewNoopLogger(), wrongGenDoc, wrongPrivVals, tip)
			defer func() {
				node.reactor.Stop()
				for _, r := range []BlockchainReactorPair{node, chain, wrongChain} {
					r.app.Stop()
				}
			}()
			firstSender := newBlockServer(chain.reactor.store, 0)
			if tt.firstBad {
				firstSender = newBlockServer(wrongChain.reactor.store, 0)
			}
			// The second sender claims tip, so it is asked for heights 2 and up. A
			// bad one answers height 2 only, so that block alone can get it
			// stopped before its peerTimeout. With one sender it never claims a
			// height and is never asked.
			secondSender := newBlockServer(chain.reactor.store, 0)
			if tt.secondBad {
				secondSender = newBlockServer(wrongChain.reactor.store, 2)
			}
			other := newBlockServer(chain.reactor.store, 0)
			close(other.release)

			ctx, cancelFn := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancelFn()
			_, transports := p2pTesting.MakeConnectedPeers(t, ctx, p2pTesting.TestingConfig{
				Count:  4,
				P2PCfg: config.P2P,
				SwitchOptions: map[int][]p2p.SwitchOption{
					0: {p2p.WithReactor("BLOCKCHAIN", node.reactor)},
					1: {p2p.WithReactor("BLOCKCHAIN", firstSender)},
					2: {p2p.WithReactor("BLOCKCHAIN", secondSender)},
					3: {p2p.WithReactor("BLOCKCHAIN", other)},
				},
				Channels: []byte{BlockchainChannel},
			})
			pool := node.reactor.pool
			peers := node.reactor.Switch.Peers()
			firstID, secondID, otherID := transports[1].NetAddress().ID, transports[2].NetAddress().ID, transports[3].NetAddress().ID
			wantStopped := map[p2pTypes.ID]bool{firstID: tt.firstBad, otherID: false}

			if tt.oneSender {
				firstSender.claim(tip)
				waitAssigned(t, pool, 1, firstID)
				waitAssigned(t, pool, 2, firstID)
			} else {
				firstSender.claim(1)
				waitAssigned(t, pool, 1, firstID)
				close(firstSender.release)
				secondSender.claim(tip)
				waitAssigned(t, pool, 2, secondID)
				wantStopped[secondID] = tt.secondBad
			}
			other.claim(tip)
			require.Eventually(t, func() bool { return hasPeer(pool, otherID) }, 2*time.Second, time.Millisecond)

			if tt.oneSender {
				close(firstSender.release)
			} else {
				close(secondSender.release)
			}
			for id, bad := range wantStopped {
				if bad {
					// Less than peerTimeout, past which the pool stops a silent
					// peer anyway.
					require.Eventually(t, func() bool { return peers.Get(id) == nil },
						peerTimeout/2, time.Millisecond, "%s was not stopped for its block", id)
				}
			}
			// The block at tip has no next block carrying its commit, so sync
			// stops one short.
			assert.Eventually(t, func() bool { return node.reactor.store.Height() >= tip-1 },
				5*time.Second, time.Millisecond, "sync never reached tip-1")
			for id, bad := range wantStopped {
				if !bad {
					assert.NotNil(t, peers.Get(id), "%s sent no bad block and was stopped", id)
				}
			}
		})
	}
}

// NOTE: This is too hard to test without
// an easy way to add test peer to switch
// or without significant refactoring of the module.
// Alternatively we could actually dial a TCP conn but
// that seems extreme.
func TestFlappyBadBlockStopsPeer(t *testing.T) {
	t.Parallel()

	testutils.FilterStability(t, testutils.Flappy)

	config, _ = cfg.ResetTestRoot("blockchain_reactor_test")
	defer os.RemoveAll(config.RootDir)
	genDoc, privVals := randGenesisDoc(1, false, 30)

	maxBlockHeight := int64(148)

	otherChain := newBlockchainReactor(log.NewNoopLogger(), genDoc, privVals, maxBlockHeight)
	defer func() {
		otherChain.reactor.Stop()
		otherChain.app.Stop()
	}()

	var (
		reactorPairs = make([]BlockchainReactorPair, 4)
		options      = make(map[int][]p2p.SwitchOption)
	)

	for i := range reactorPairs {
		height := int64(0)
		if i == 0 {
			height = maxBlockHeight
		}

		reactorPairs[i] = newBlockchainReactor(log.NewNoopLogger(), genDoc, privVals, height)

		options[i] = []p2p.SwitchOption{
			p2p.WithReactor("BLOCKCHAIN", reactorPairs[i].reactor),
		}
	}

	ctx, cancelFn := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelFn()

	testingCfg := p2pTesting.TestingConfig{
		Count:         4,
		P2PCfg:        config.P2P,
		SwitchOptions: options,
		Channels:      []byte{BlockchainChannel},
	}

	_, transports := p2pTesting.MakeConnectedPeers(t, ctx, testingCfg)

	defer func() {
		for _, r := range reactorPairs {
			r.reactor.Stop()
			r.app.Stop()
		}
	}()

	require.Eventually(t, reactorPairs[3].reactor.pool.IsCaughtUp,
		30*time.Second, time.Second, "node 3 did not catch up")

	// at this time, reactors[0-3] is the newest
	assert.Equal(t, 3, len(reactorPairs[1].reactor.Switch.Peers().List()))

	// mark reactorPairs[3] is an invalid peer
	reactorPairs[3].reactor.store = otherChain.reactor.store

	lastReactorPair := newBlockchainReactor(log.NewNoopLogger(), genDoc, privVals, 0)
	reactorPairs = append(reactorPairs, lastReactorPair)

	persistentPeers := make([]*p2pTypes.NetAddress, 0, len(transports))

	for _, tr := range transports {
		addr := tr.NetAddress()
		persistentPeers = append(persistentPeers, &addr)
	}

	for i, opt := range options {
		opt = append(opt, p2p.WithPersistentPeers(persistentPeers))

		options[i] = opt
	}

	ctx, cancelFn = context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelFn()

	testingCfg = p2pTesting.TestingConfig{
		Count:         1,
		P2PCfg:        config.P2P,
		SwitchOptions: options,
		Channels:      []byte{BlockchainChannel},
	}

	p2pTesting.MakeConnectedPeers(t, ctx, testingCfg)

	require.Eventually(t, func() bool {
		return lastReactorPair.reactor.pool.IsCaughtUp() || len(lastReactorPair.reactor.Switch.Peers().List()) == 0
	}, 30*time.Second, time.Second, "the new node neither caught up nor lost its peers")

	assert.True(t, len(lastReactorPair.reactor.Switch.Peers().List()) < len(reactorPairs)-1)
}

func TestBcBlockRequestMessageValidateBasic(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		testName      string
		requestHeight int64
		expectErr     bool
	}{
		{"Valid Request Message", 0, false},
		{"Valid Request Message", 1, false},
		{"Invalid Request Message", -1, true},
	}

	for _, tc := range testCases {
		t.Run(tc.testName, func(t *testing.T) {
			t.Parallel()

			request := bcBlockRequestMessage{Height: tc.requestHeight}
			assert.Equal(t, tc.expectErr, request.ValidateBasic() != nil, "Validate Basic had an unexpected result")
		})
	}
}

func TestBcNoBlockResponseMessageValidateBasic(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		testName          string
		nonResponseHeight int64
		expectErr         bool
	}{
		{"Valid Non-Response Message", 0, false},
		{"Valid Non-Response Message", 1, false},
		{"Invalid Non-Response Message", -1, true},
	}

	for _, tc := range testCases {
		t.Run(tc.testName, func(t *testing.T) {
			t.Parallel()

			nonResponse := bcNoBlockResponseMessage{Height: tc.nonResponseHeight}
			assert.Equal(t, tc.expectErr, nonResponse.ValidateBasic() != nil, "Validate Basic had an unexpected result")
		})
	}
}

func TestBcStatusRequestMessageValidateBasic(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		testName      string
		requestHeight int64
		expectErr     bool
	}{
		{"Valid Request Message", 0, false},
		{"Valid Request Message", 1, false},
		{"Invalid Request Message", -1, true},
	}

	for _, tc := range testCases {
		t.Run(tc.testName, func(t *testing.T) {
			t.Parallel()

			request := bcStatusRequestMessage{Height: tc.requestHeight}
			assert.Equal(t, tc.expectErr, request.ValidateBasic() != nil, "Validate Basic had an unexpected result")
		})
	}
}

func TestBcStatusResponseMessageValidateBasic(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		testName       string
		responseHeight int64
		expectErr      bool
	}{
		{"Valid Response Message", 0, false},
		{"Valid Response Message", 1, false},
		{"Invalid Response Message", -1, true},
	}

	for _, tc := range testCases {
		t.Run(tc.testName, func(t *testing.T) {
			t.Parallel()

			response := bcStatusResponseMessage{Height: tc.responseHeight}
			assert.Equal(t, tc.expectErr, response.ValidateBasic() != nil, "Validate Basic had an unexpected result")
		})
	}
}

// TestNewBlockchainReactor_InitialHeight verifies that NewBlockchainReactor does
// not panic when InitialHeight > 1 causes state.LastBlockHeight > 0 on a fresh
// chain where the block store is still empty (Height() == 0).
func TestNewBlockchainReactor_InitialHeight(t *testing.T) {
	t.Parallel()

	config, _ = cfg.ResetTestRoot("blockchain_reactor_initial_height_test")
	defer os.RemoveAll(config.RootDir)

	genDoc, _ := randGenesisDoc(1, false, 30)
	state, err := sm.MakeGenesisState(genDoc)
	assert.NoError(t, err)

	// Simulate the Handshaker setting LastBlockHeight = InitialHeight - 1
	// after InitChain with InitialHeight = 100.
	state.LastBlockHeight = 99

	db := memdb.NewMemDB()
	sm.SaveState(db, state)
	blockExec := sm.NewBlockExecutor(db, log.NewNoopLogger(), nil, mock.Mempool{})

	// Empty block store: Height() == 0, no blocks committed yet.
	blockStore := store.NewBlockStore(memdb.NewMemDB())

	// Must not panic even though state.LastBlockHeight (99) != store.Height() (0).
	assert.NotPanics(t, func() {
		_ = NewBlockchainReactor(state.Copy(), blockExec, blockStore, false, nil)
	})
}

// TestBlockPoolStartsAtInitialHeight verifies that when InitialHeight > 1,
// the BlockPool starts syncing at InitialHeight (not height 1).
// This test demonstrates a bug: the pool uses store.Height()+1 = 1 instead
// of state.LastBlockHeight+1 = InitialHeight.
func TestBlockPoolStartsAtInitialHeight(t *testing.T) {
	t.Parallel()

	config, _ = cfg.ResetTestRoot("blockchain_reactor_pool_height_test")
	defer os.RemoveAll(config.RootDir)

	genDoc, _ := randGenesisDoc(1, false, 30)
	state, err := sm.MakeGenesisState(genDoc)
	assert.NoError(t, err)

	// Simulate Handshaker with InitialHeight = 100.
	initialHeight := int64(100)
	state.LastBlockHeight = initialHeight - 1 // 99

	db := memdb.NewMemDB()
	sm.SaveState(db, state)
	blockExec := sm.NewBlockExecutor(db, log.NewNoopLogger(), nil, mock.Mempool{})
	blockStore := store.NewBlockStore(memdb.NewMemDB())

	bcR := NewBlockchainReactor(state.Copy(), blockExec, blockStore, true, nil)

	// The pool should start at initialHeight (100), not at 1.
	poolHeight, _, _ := bcR.pool.GetStatus()
	assert.Equal(t, initialHeight, poolHeight,
		"BlockPool should start at InitialHeight (%d), got %d", initialHeight, poolHeight)
}

// ----------------------------------------------
// utility funcs

func makeTxs(height int64) (txs []types.Tx) {
	for i := range 10 {
		txs = append(txs, types.Tx([]byte{byte(height), byte(i)}))
	}
	return txs
}

func makeBlock(height int64, state sm.State, lastCommit *types.Commit) *types.Block {
	block, _ := state.MakeBlock(height, makeTxs(height), lastCommit, state.Validators.GetProposer().Address)
	return block
}

// blockServer is a peer's reactor that claims a height when told to, and
// answers block requests from blockStore once release is closed.
type blockServer struct {
	p2p.BaseReactor
	blockStore *store.BlockStore
	onlyHeight int64 // when non-zero, the one height it answers; other requests get no reply
	release    chan struct{}
}

func newBlockServer(blockStore *store.BlockStore, onlyHeight int64) *blockServer {
	bs := &blockServer{blockStore: blockStore, onlyHeight: onlyHeight, release: make(chan struct{})}
	bs.BaseReactor = *p2p.NewBaseReactor("blockServer", bs)
	return bs
}

func (*blockServer) GetChannels() []*p2p.ChannelDescriptor {
	return (&BlockchainReactor{}).GetChannels()
}

func (bs *blockServer) claim(height int64) {
	bs.Switch.Broadcast(BlockchainChannel, amino.MustMarshalAny(&bcStatusResponseMessage{height}))
}

func (bs *blockServer) Receive(_ byte, src p2p.PeerConn, msgBytes []byte) {
	msg, err := decodeMsg(msgBytes)
	if err != nil {
		return
	}
	if req, ok := msg.(*bcBlockRequestMessage); ok && (bs.onlyHeight == 0 || req.Height == bs.onlyHeight) {
		<-bs.release
		src.Send(BlockchainChannel, amino.MustMarshalAny(&bcBlockResponseMessage{Block: bs.blockStore.LoadBlock(req.Height)}))
	}
}

type testApp struct {
	abci.BaseApplication
}

var _ abci.Application = (*testApp)(nil)

func (app *testApp) Info(req abci.RequestInfo) (resInfo abci.ResponseInfo) {
	return abci.ResponseInfo{}
}

func (app *testApp) BeginBlock(req abci.RequestBeginBlock) abci.ResponseBeginBlock {
	return abci.ResponseBeginBlock{}
}

func (app *testApp) EndBlock(req abci.RequestEndBlock) abci.ResponseEndBlock {
	return abci.ResponseEndBlock{}
}

func (app *testApp) DeliverTx(req abci.RequestDeliverTx) abci.ResponseDeliverTx {
	return abci.ResponseDeliverTx{ResponseBase: abci.ResponseBase{Events: []abci.Event{}}}
}

func (app *testApp) CheckTx(req abci.RequestCheckTx) abci.ResponseCheckTx {
	return abci.ResponseCheckTx{}
}

func (app *testApp) Commit() abci.ResponseCommit {
	return abci.ResponseCommit{}
}

func (app *testApp) Query(reqQuery abci.RequestQuery) (resQuery abci.ResponseQuery) {
	return
}

// A block +2/3 of the validators signed is the one every peer serves, so when
// such a block fails ValidateBasic, verifyPair still rejects first and not
// second, whose commit verified.
func TestVerifyPairRejectsCommittedFirstFailingValidateBasic(t *testing.T) {
	config, _ = cfg.ResetTestRoot("verify_pair_committed_first")
	defer os.RemoveAll(config.RootDir)
	genDoc, privVals := randGenesisDoc(1, false, 30)
	state, err := sm.LoadStateFromDBOrGenesisDoc(memdb.NewMemDB(), genDoc)
	require.NoError(t, err)

	first := makeBlock(1, state, types.NewCommit(types.BlockID{}, nil))
	first.DataHash = make([]byte, 32) // no longer the hash of first.Data
	for i := range first.DataHash {
		first.DataHash[i] = 1
	}
	parts := first.MakePartSet(types.BlockPartSizeBytes)
	firstID := types.BlockID{Hash: first.Hash(), PartsHeader: parts.Header()}

	vote, err := types.MakeVote(1, firstID, state.Validators, privVals[0], genDoc.ChainID)
	require.NoError(t, err)
	second := &types.Block{LastCommit: types.NewCommit(firstID, []*types.CommitSig{vote.CommitSig()})}
	require.NoError(t, state.Validators.VerifyCommit(genDoc.ChainID, firstID, 1, second.LastCommit))

	rejected, err := verifyPair(genDoc.ChainID, state.Validators, firstID, first, second)
	require.ErrorContains(t, err, "DataHash")
	require.Same(t, first, rejected)
}
