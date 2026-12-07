package node

// Ignore pprof import for gosec, as profiling
// is enabled by the user by setting a profiling address

import (
	"bytes"
	goerrors "errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/cors"

	"github.com/gnolang/gno/tm2/pkg/bft/appconn"
	"github.com/gnolang/gno/tm2/pkg/bft/privval"
	"github.com/gnolang/gno/tm2/pkg/bft/state/eventstore/file"
	"github.com/gnolang/gno/tm2/pkg/p2p/conn"
	"github.com/gnolang/gno/tm2/pkg/p2p/discovery"
	p2pTypes "github.com/gnolang/gno/tm2/pkg/p2p/types"

	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	bc "github.com/gnolang/gno/tm2/pkg/bft/blockchain"
	cfg "github.com/gnolang/gno/tm2/pkg/bft/config"
	cs "github.com/gnolang/gno/tm2/pkg/bft/consensus"
	mempl "github.com/gnolang/gno/tm2/pkg/bft/mempool"
	"github.com/gnolang/gno/tm2/pkg/bft/proxy"
	rpccore "github.com/gnolang/gno/tm2/pkg/bft/rpc/core"
	_ "github.com/gnolang/gno/tm2/pkg/bft/rpc/core/types"
	rpcserver "github.com/gnolang/gno/tm2/pkg/bft/rpc/lib/server"
	sm "github.com/gnolang/gno/tm2/pkg/bft/state"
	"github.com/gnolang/gno/tm2/pkg/bft/state/eventstore"
	"github.com/gnolang/gno/tm2/pkg/bft/state/eventstore/null"
	"github.com/gnolang/gno/tm2/pkg/bft/store"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	tmtime "github.com/gnolang/gno/tm2/pkg/bft/types/time"
	"github.com/gnolang/gno/tm2/pkg/bft/version"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	dbm "github.com/gnolang/gno/tm2/pkg/db"
	"github.com/gnolang/gno/tm2/pkg/errors"
	"github.com/gnolang/gno/tm2/pkg/events"
	osm "github.com/gnolang/gno/tm2/pkg/os"
	"github.com/gnolang/gno/tm2/pkg/p2p"
	"github.com/gnolang/gno/tm2/pkg/service"
	verset "github.com/gnolang/gno/tm2/pkg/versionset"
)

// Reactors are hooks for the p2p module,
// to alert of connecting / disconnecting peers
const (
	mempoolReactorName    = "MEMPOOL"
	blockchainReactorName = "BLOCKCHAIN"
	consensusReactorName  = "CONSENSUS"
	discoveryReactorName  = "DISCOVERY"
)

const (
	mempoolModuleName    = "mempool"
	blockchainModuleName = "blockchain"
	consensusModuleName  = "consensus"
	p2pModuleName        = "p2p"
	discoveryModuleName  = "discovery"
)

// ------------------------------------------------------------------------------

// DBContext specifies config information for loading a new DB.
type DBContext struct {
	ID     string
	Config *cfg.Config
}

// DBProvider takes a DBContext and returns an instantiated DB.
type DBProvider func(*DBContext) (dbm.DB, error)

// DefaultDBProvider returns a database using the db.Backend and DBDir
// specified in the ctx.Config.
func DefaultDBProvider(ctx *DBContext) (dbm.DB, error) {
	dbType := dbm.BackendType(ctx.Config.DBBackend)
	return dbm.NewDB(ctx.ID, dbType, ctx.Config.DBDir())
}

// GenesisDocProvider returns a GenesisDoc.
// It allows the GenesisDoc to be pulled from sources other than the
// filesystem, for instance from a distributed key-value store cluster.
type GenesisDocProvider func() (*types.GenesisDoc, error)

// DefaultGenesisDocProviderFunc returns a GenesisDocProvider that loads
// the GenesisDoc from the genesis path on the filesystem.
func DefaultGenesisDocProviderFunc(genesisFile string) GenesisDocProvider {
	return func() (*types.GenesisDoc, error) {
		return types.GenesisDocFromFile(genesisFile)
	}
}

// NodeProvider takes a config and a logger and returns a ready to go Node.
type NodeProvider func(*cfg.Config, *slog.Logger) (*Node, error)

// DefaultNewNode returns a Tendermint node with default settings for the
// PrivValidator, ClientCreator, GenesisDoc, and DBProvider.
// It implements NodeProvider.
func DefaultNewNode(
	config *cfg.Config,
	genesisFile string,
	evsw events.EventSwitch,
	logger *slog.Logger,
	options ...Option,
) (*Node, error) {
	return DefaultNewNodeWithGenesisProvider(
		config,
		DefaultGenesisDocProviderFunc(genesisFile),
		evsw,
		logger,
		options...,
	)
}

// DefaultNewNodeWithGenesisProvider returns a Tendermint node with default
// settings for the PrivValidator, ClientCreator, and DBProvider, but uses the
// supplied GenesisDocProvider in place of the on-disk loader. This is the seam
// callers use to inject custom genesis loading (for example, a streaming
// loader that avoids reading the entire genesis file into memory).
func DefaultNewNodeWithGenesisProvider(
	config *cfg.Config,
	genesisDocProvider GenesisDocProvider,
	evsw events.EventSwitch,
	logger *slog.Logger,
	options ...Option,
) (*Node, error) {
	return newNodeWithDBProvider(config, genesisDocProvider, DefaultDBProvider, evsw, logger, options...)
}

// newNodeWithDBProvider is DefaultNewNodeWithGenesisProvider with the
// DBProvider left to the caller.
func newNodeWithDBProvider(
	config *cfg.Config,
	genesisDocProvider GenesisDocProvider,
	dbProvider DBProvider,
	evsw events.EventSwitch,
	logger *slog.Logger,
	options ...Option,
) (*Node, error) {
	nodeKey, err := p2pTypes.LoadOrMakeNodeKey(config.NodeKeyFile())
	if err != nil {
		return nil, err
	}

	appClientCreator := proxy.DefaultClientCreator(
		config.LocalApp,
		config.ProxyApp,
		config.ABCI,
		config.DBDir(),
	)

	privVal, err := privval.NewPrivValidatorFromConfig(
		config.Consensus.PrivValidator,
		nodeKey.PrivKey,
		logger.With("module", "remote_signer_client"),
	)
	if err != nil {
		return nil, err
	}

	return NewNode(
		config,
		privVal,
		nodeKey,
		appClientCreator,
		genesisDocProvider,
		dbProvider,
		evsw,
		logger,
		options...,
	)
}

// Option sets a parameter for the node.
type Option func(*Node)

// WithEarlyStart starts RPC and P2P before genesis time,
// deferring only consensus until the genesis timestamp is reached.
func WithEarlyStart() Option {
	return func(n *Node) {
		n.earlyStart = true
	}
}

// ------------------------------------------------------------------------------

// Node is the highest level interface to a full Tendermint node.
// It includes all configuration information and running services.
type Node struct {
	service.BaseService

	// config
	config        *cfg.Config
	genesisDoc    *types.GenesisDoc   // initial validator set
	privValidator types.PrivValidator // local node's validator key

	// network
	transport        *p2p.MultiplexTransport
	sw               *p2p.MultiplexSwitch // p2p connections
	discoveryReactor *discovery.Reactor   // discovery reactor
	nodeInfo         p2pTypes.NodeInfo
	nodeKey          *p2pTypes.NodeKey // our node privkey
	isListening      bool

	// services
	evsw              events.EventSwitch
	stateDB           dbm.DB
	blockStore        *store.BlockStore // store the blockchain to disk
	bcReactor         p2p.Reactor       // for fast-syncing
	mempoolReactor    *mempl.Reactor    // for gossipping transactions
	mempool           mempl.Mempool
	consensusState    *cs.ConsensusState   // latest consensus state
	consensusReactor  *cs.ConsensusReactor // for participating in the consensus
	proxyApp          appconn.AppConns     // connection to the application
	rpcListeners      []net.Listener       // rpc servers
	rpcEnv            *rpccore.Environment // per-node RPC handler state
	txEventStore      eventstore.TxEventStore
	eventStoreService *eventstore.Service
	firstBlockSignal  <-chan struct{}

	earlyStart    bool                   // start RPC+P2P before genesis time, defer only consensus
	queryRunsCode func(path string) bool // from an abci.CodeExecutionQuerier app; nil otherwise
}

// initDBs opens the block store's and the state's databases, wrapped so that
// block sync can hold their writes (see bc.BlockchainReactor.SetDeferredWrites);
// until it does, every call passes through.
func initDBs(config *cfg.Config, dbProvider DBProvider) (blockStoreDB, stateDB *dbm.HoldingDB, err error) {
	db, err := dbProvider(&DBContext{"blockstore", config})
	if err != nil {
		return nil, nil, err
	}
	blockStoreDB = dbm.NewHoldingDB(db)

	db, err = dbProvider(&DBContext{"state", config})
	if err != nil {
		return nil, nil, err
	}
	stateDB = dbm.NewHoldingDB(db)

	return blockStoreDB, stateDB, nil
}

func createAndStartProxyAppConns(clientCreator proxy.ClientCreator, logger *slog.Logger) (appconn.AppConns, error) {
	proxyApp := appconn.NewAppConns(clientCreator)
	proxyApp.SetLogger(logger.With("module", "proxy"))
	if err := proxyApp.Start(); err != nil {
		return nil, fmt.Errorf("error starting proxy app connections: %w", err)
	}
	return proxyApp, nil
}

func createAndStartEventStoreService(
	cfg *cfg.Config,
	evsw events.EventSwitch,
	logger *slog.Logger,
) (*eventstore.Service, eventstore.TxEventStore, error) {
	var (
		err          error
		txEventStore eventstore.TxEventStore
	)

	// Instantiate the event store based on the configuration
	switch cfg.TxEventStore.EventStoreType {
	case file.EventStoreType:
		// Transaction events should be logged to files
		txEventStore, err = file.NewTxEventStore(cfg.TxEventStore)
		if err != nil {
			return nil, nil, fmt.Errorf("unable to create file tx event store, %w", err)
		}
	default:
		// Transaction event storing should be omitted
		txEventStore = null.NewNullEventStore()
	}

	indexerService := eventstore.NewEventStoreService(txEventStore, evsw)
	indexerService.SetLogger(logger.With("module", "eventstore"))
	if err := indexerService.Start(); err != nil {
		return nil, nil, err
	}

	return indexerService, txEventStore, nil
}

func doHandshake(stateDB dbm.DB, state sm.State, blockStore sm.BlockStore,
	genDoc *types.GenesisDoc, evsw events.EventSwitch, proxyApp appconn.AppConns, consensusLogger *slog.Logger,
) error {
	handshaker := cs.NewHandshaker(stateDB, state, blockStore, genDoc)
	handshaker.SetLogger(consensusLogger)
	handshaker.SetEventSwitch(evsw)
	if err := handshaker.Handshake(proxyApp); err != nil {
		return fmt.Errorf("error during handshake: %w", err)
	}
	return nil
}

func logNodeStartupInfo(state sm.State, pubKey crypto.PubKey, logger, consensusLogger *slog.Logger) {
	// Log the version info.
	logger.Info("Version info",
		"version", version.Version,
	)

	addr := pubKey.Address()
	// Log whether this node is a validator or an observer
	if state.Validators.HasAddress(addr) {
		consensusLogger.Info("This node is a validator", "addr", addr, "pubKey", pubKey)
	} else {
		consensusLogger.Info("This node is not a validator", "addr", addr, "pubKey", pubKey)
	}
}

func onlyValidatorIsUs(state sm.State, privVal types.PrivValidator) bool {
	if state.Validators.Size() > 1 {
		return false
	}
	addr, _ := state.Validators.GetByIndex(0)
	return privVal.PubKey().Address() == addr
}

func createMempoolAndMempoolReactor(config *cfg.Config, proxyApp appconn.AppConns,
	state sm.State, logger *slog.Logger,
) (*mempl.Reactor, *mempl.CListMempool) {
	mempool := mempl.NewCListMempool(
		config.Mempool,
		proxyApp.Mempool(),
		state.LastBlockHeight,
		state.ConsensusParams.Block.MaxTxBytes,
		mempl.WithPreCheck(sm.TxPreCheck(state)),
	)
	mempoolLogger := logger.With("module", mempoolModuleName)
	mempoolReactor := mempl.NewReactor(config.Mempool, mempool)
	mempoolReactor.SetLogger(mempoolLogger)

	if config.Consensus.WaitForTxs() {
		mempool.EnableTxsAvailable()
	}
	return mempoolReactor, mempool
}

func createBlockchainReactor(
	state sm.State,
	blockExec *sm.BlockExecutor,
	blockStore *store.BlockStore,
	fastSync bool,
	switchToConsensusFn bc.SwitchToConsensusFn,
	logger *slog.Logger,
) (bcReactor *bc.BlockchainReactor, err error) {
	bcReactor = bc.NewBlockchainReactor(
		state.Copy(),
		blockExec,
		blockStore,
		fastSync,
		switchToConsensusFn,
	)

	bcReactor.SetLogger(logger.With("module", blockchainModuleName))
	return bcReactor, nil
}

func createConsensusReactor(config *cfg.Config,
	state sm.State,
	blockExec *sm.BlockExecutor,
	blockStore sm.BlockStore,
	mempool *mempl.CListMempool,
	privValidator types.PrivValidator,
	fastSync bool,
	evsw events.EventSwitch,
	consensusLogger *slog.Logger,
) (*cs.ConsensusReactor, *cs.ConsensusState) {
	consensusState := cs.NewConsensusState(
		config.Consensus,
		state.Copy(),
		blockExec,
		blockStore,
		mempool,
		cs.NoOpEvidencePool{},
	)
	consensusState.SetLogger(consensusLogger)
	if privValidator != nil {
		consensusState.SetPrivValidator(privValidator)
	}
	consensusReactor := cs.NewConsensusReactor(consensusState, fastSync)
	consensusReactor.SetLogger(consensusLogger)
	consensusReactor.SetEventSwitch(evsw)
	// services which will be publishing and/or subscribing for messages (events)
	// consensusReactor will set it on consensusState and blockExecutor
	return consensusReactor, consensusState
}

type nodeReactor struct {
	name    string
	reactor p2p.Reactor
}

// parseSeedAddrs parses the seed node addresses from the node configuration.
// Seeds are only meaningful alongside peer discovery: a seed connection exists
// to ask the seed for peers, which requires the discovery reactor
func parseSeedAddrs(config *cfg.Config, logger *slog.Logger) []*p2pTypes.NetAddress {
	seedAddrs := parseConfiguredAddrs(config.P2P.Seeds, "seed", logger)
	if len(seedAddrs) == 0 {
		return nil
	}

	if !config.P2P.PeerExchange {
		logger.Warn("ignoring configured seed nodes, peer exchange is disabled")

		return nil
	}

	return seedAddrs
}

// parseConfiguredAddrs parses a comma separated list of peer addresses from the
// node configuration. A malformed entry is reported and dropped. An entry whose
// hostname does not resolve yet is reported and kept: it is resolved when dialed
func parseConfiguredAddrs(list, kind string, logger *slog.Logger) []*p2pTypes.NetAddress {
	entries := splitAndTrimEmpty(list, ",", " ")
	addrs := make([]*p2pTypes.NetAddress, 0, len(entries))

	for _, entry := range entries {
		addr, err := p2pTypes.NewConfiguredNetAddress(entry)
		if err != nil {
			logger.Error("invalid "+kind+" address", "err", err)

			continue
		}

		if addr.IP == nil {
			logger.Warn(
				kind+" hostname does not resolve yet, it is resolved when dialed",
				"address", entry,
			)
		}

		addrs = append(addrs, addr)
	}

	return addrs
}

// configuredString renders a configured address with the host it was listed
// with, so an address whose hostname has not resolved yet shows that hostname
func configuredString(addr *p2pTypes.NetAddress) string {
	if addr.Hostname == "" {
		return addr.String()
	}

	return p2pTypes.NetAddressString(
		addr.ID,
		net.JoinHostPort(addr.Hostname, strconv.FormatUint(uint64(addr.Port), 10)),
	)
}

// parsePersistentPeerAddrs parses the persistent peer addresses from the node
// configuration, keeping one address per peer ID (see dedupePersistentPeerAddrs).
// An address whose hostname does not resolve yet is kept as configured
func parsePersistentPeerAddrs(config *cfg.Config, logger *slog.Logger) []*p2pTypes.NetAddress {
	parsed := parseConfiguredAddrs(config.P2P.PersistentPeers, "persistent peer", logger)

	return dedupePersistentPeerAddrs(parsed, logger)
}

// dedupePersistentPeerAddrs keeps a single configured address per persistent
// peer: when the same peer ID is listed more than once, only the last entry is
// kept, at the position of the ID's first appearance. An earlier entry is
// reported unless it is listed identically to the one kept: entries are
// compared as configured, since each hostname is looked up on its own and a
// round-robin name can resolve to another IP for each entry
func dedupePersistentPeerAddrs(parsed []*p2pTypes.NetAddress, logger *slog.Logger) []*p2pTypes.NetAddress {
	lastAddrs := make(map[p2pTypes.ID]*p2pTypes.NetAddress, len(parsed))
	for _, addr := range parsed {
		lastAddrs[addr.ID] = addr
	}

	peerAddrs := make([]*p2pTypes.NetAddress, 0, len(lastAddrs))
	seen := make(map[p2pTypes.ID]struct{}, len(lastAddrs))

	for _, addr := range parsed {
		last := lastAddrs[addr.ID]

		if configuredString(addr) != configuredString(last) {
			logger.Warn(
				"persistent peer listed more than once, only its last address is dialed",
				"id", addr.ID,
				"ignored", configuredString(addr),
				"dialed", configuredString(last),
			)
		}

		if _, ok := seen[addr.ID]; ok {
			continue
		}

		seen[addr.ID] = struct{}{}
		peerAddrs = append(peerAddrs, last)
	}

	return peerAddrs
}

// NewNode returns a new, ready to go, Tendermint Node.
func NewNode(config *cfg.Config,
	privValidator types.PrivValidator,
	nodeKey *p2pTypes.NodeKey,
	clientCreator appconn.ClientCreator,
	genesisDocProvider GenesisDocProvider,
	dbProvider DBProvider,
	evsw events.EventSwitch,
	logger *slog.Logger,
	options ...Option,
) (*Node, error) {
	blockStoreDB, stateDB, err := initDBs(config, dbProvider)
	if err != nil {
		return nil, err
	}
	blockStore := store.NewBlockStore(blockStoreDB)

	state, genDoc, err := LoadStateFromDBOrGenesisDocProvider(stateDB, genesisDocProvider)
	if err != nil {
		return nil, err
	}

	// Create the proxyApp and establish connections to the ABCI app (consensus, mempool, query).
	proxyApp, err := createAndStartProxyAppConns(clientCreator, logger)
	if err != nil {
		return nil, err
	}

	// Signal readiness when the node produces or receives its first block.
	const readinessListenerID = "first_block_listener"

	cFirstBlock := make(chan struct{})
	if blockStore.Height() > 0 {
		close(cFirstBlock)
	} else {
		var once sync.Once
		evsw.AddListener(readinessListenerID, func(ev events.Event) {
			if _, ok := ev.(types.EventNewBlock); ok {
				once.Do(func() {
					close(cFirstBlock)
					evsw.RemoveListener(readinessListenerID)
				})
			}
		})
	}

	// Transaction event storing
	eventStoreService, txEventStore, err := createAndStartEventStoreService(config, evsw, logger)
	if err != nil {
		return nil, err
	}

	// Create the handshaker, which calls RequestInfo, sets the AppVersion on the state,
	// and replays any blocks as necessary to sync tendermint with the app.
	consensusLogger := logger.With("module", consensusModuleName)
	if err := doHandshake(stateDB, state, blockStore, genDoc, evsw, proxyApp, consensusLogger); err != nil {
		return nil, err
	}

	// Reload the state. It will have the Version.Consensus.App set by the
	// Handshake, and may have other modifications as well (ie. depending on
	// what happened during block replay).
	state = sm.LoadState(stateDB)

	logNodeStartupInfo(state, privValidator.PubKey(), logger, consensusLogger)

	// Decide whether to fast-sync or not
	// We don't fast-sync when the only validator is us.
	fastSync := config.FastSyncMode && !onlyValidatorIsUs(state, privValidator)

	// Make MempoolReactor
	mempoolReactor, mempool := createMempoolAndMempoolReactor(config, proxyApp, state, logger)

	// make block executor for consensus and blockchain reactors to execute blocks
	blockExec := sm.NewBlockExecutor(
		stateDB,
		logger.With("module", "state"),
		proxyApp.Consensus(),
		mempool,
	)

	// Make ConsensusReactor
	consensusReactor, consensusState := createConsensusReactor(
		config, state, blockExec, blockStore, mempool,
		privValidator, fastSync, evsw, consensusLogger,
	)

	// Make BlockchainReactor
	bcReactor, err := createBlockchainReactor(
		state,
		blockExec,
		blockStore,
		fastSync,
		consensusReactor.SwitchToConsensus,
		logger,
	)
	if err != nil {
		return nil, errors.Wrap(err, "could not create blockchain reactor")
	}
	var queryRunsCode func(path string) bool
	if local, ok := clientCreator.(interface{ LocalApp() abci.Application }); ok {
		app := local.LocalApp()
		if dc, ok := app.(abci.DeferredCommitter); ok {
			bcReactor.SetDeferredWrites(dc)
		}
		if q, ok := app.(abci.CodeExecutionQuerier); ok {
			queryRunsCode = q.QueryRunsCode
		}
	}

	reactors := []nodeReactor{
		{
			mempoolReactorName, mempoolReactor,
		},
		{
			blockchainReactorName, bcReactor,
		},
		{
			consensusReactorName, consensusReactor,
		},
	}

	nodeInfo, err := makeNodeInfo(config, nodeKey, txEventStore, genDoc, state)
	if err != nil {
		return nil, errors.Wrap(err, "error making NodeInfo")
	}

	p2pLogger := logger.With("module", p2pModuleName)

	// Setup the multiplex transport, used by the P2P switch
	transport := p2p.NewMultiplexTransport(
		nodeInfo,
		*nodeKey,
		conn.MConfigFromP2P(config.P2P),
		p2pLogger.With("transport", "multiplex"),
		p2p.WithTransportAllowDuplicateIP(config.P2P.AllowDuplicateIP),
	)

	var discoveryReactor *discovery.Reactor

	if config.P2P.PeerExchange {
		// Set up the persistent peer store so discovered peers survive restarts.
		// The store file lives in the config directory alongside the node key.
		addrBookPath := config.P2P.AddrBookFile()

		if err := osm.EnsureDir(filepath.Dir(addrBookPath), cfg.DefaultDirPerm); err != nil {
			return nil, fmt.Errorf("unable to create address book directory, %w", err)
		}

		discoveryStore, err := discovery.NewStore(
			addrBookPath,
			*nodeInfo.NetAddress,
			discovery.WithLogger(logger.With("module", discoveryModuleName)),
		)
		if err != nil {
			return nil, fmt.Errorf("unable to initialize peer store, %w", err)
		}

		discoveryReactor = discovery.NewReactor(discoveryStore)

		discoveryReactor.SetLogger(logger.With("module", discoveryModuleName))

		reactors = append(reactors, nodeReactor{
			name:    discoveryReactorName,
			reactor: discoveryReactor,
		})
	}

	// Setup MultiplexSwitch.
	peerAddrs := parsePersistentPeerAddrs(config, p2pLogger)

	// Parse the seed node addresses
	seedAddrs := parseSeedAddrs(config, p2pLogger)

	// Parse the private peer IDs
	privatePeerIDs, errs := p2pTypes.NewIDFromStrings(
		splitAndTrimEmpty(config.P2P.PrivatePeerIDs, ",", " "),
	)
	for _, err = range errs {
		p2pLogger.Error("invalid private peer ID", "err", err)
	}

	// Prepare the misc switch options
	opts := []p2p.SwitchOption{
		p2p.WithPersistentPeers(peerAddrs),
		p2p.WithSeeds(seedAddrs),
		p2p.WithPrivatePeers(privatePeerIDs),
		p2p.WithMaxInboundPeers(config.P2P.MaxNumInboundPeers),
		p2p.WithMaxOutboundPeers(config.P2P.MaxNumOutboundPeers),
		p2p.WithAllowDuplicateIP(config.P2P.AllowDuplicateIP),
	}

	// Prepare the reactor switch options
	for _, r := range reactors {
		opts = append(opts, p2p.WithReactor(r.name, r.reactor))
	}

	sw := p2p.NewMultiplexSwitch(
		transport,
		opts...,
	)

	sw.SetLogger(p2pLogger)

	p2pLogger.Info("P2P Node ID", "ID", nodeKey.ID(), "file", config.NodeKeyFile())

	if config.ProfListenAddress != "" {
		server := &http.Server{
			Addr:              config.ProfListenAddress,
			ReadHeaderTimeout: 60 * time.Second,
		}

		go func() {
			logger.Error("Profile server", "err", server.ListenAndServe())
		}()
	}

	node := &Node{
		config:        config,
		genesisDoc:    genDoc,
		privValidator: privValidator,

		transport:        transport,
		sw:               sw,
		discoveryReactor: discoveryReactor,
		nodeInfo:         nodeInfo,
		nodeKey:          nodeKey,

		evsw:              evsw,
		stateDB:           stateDB,
		blockStore:        blockStore,
		bcReactor:         bcReactor,
		mempoolReactor:    mempoolReactor,
		mempool:           mempool,
		consensusState:    consensusState,
		consensusReactor:  consensusReactor,
		proxyApp:          proxyApp,
		txEventStore:      txEventStore,
		eventStoreService: eventStoreService,
		firstBlockSignal:  cFirstBlock,
		queryRunsCode:     queryRunsCode,
	}
	node.BaseService = *service.NewBaseService(logger, "Node", node)

	for _, option := range options {
		option(node)
	}

	return node, nil
}

// OnStart starts the Node. It implements service.Service.
func (n *Node) OnStart() error {
	genTime := n.genesisDoc.GenesisTime

	if !n.earlyStart {
		// Default: block everything until genesis time.
		now := tmtime.Now()
		if genTime.After(now) {
			n.Logger.Info("Genesis time is in the future. Sleeping until then...", "genTime", genTime)
			time.Sleep(genTime.Sub(now))
		}
	} else if genTime.After(tmtime.Now()) {
		n.Logger.Info("Genesis time is in the future. Starting RPC+P2P early (-x-early-start)", "genTime", genTime)
	}

	// Build the per-node RPC Environment. This is done separately from
	// startRPC(), as rpcEnv is also used to back Local clients
	// (rpc/client) which work without a network connection.
	n.configureRPC()
	if err := n.rpcEnv.Start(); err != nil {
		return err
	}

	// Start the RPC server before the P2P server
	// so we can eg. receive txs for the first block
	if n.config.RPC.ListenAddress != "" {
		listeners, err := n.startRPC()
		if err != nil {
			return err
		}
		n.rpcListeners = listeners
	}

	// Start the transport.
	// The listen address for the transport needs to be an address within reach of the machine NIC
	listenAddress := p2pTypes.NetAddressString(n.nodeKey.ID(), n.config.P2P.ListenAddress)

	addr, err := p2pTypes.NewNetAddressFromString(listenAddress)
	if err != nil {
		return fmt.Errorf("unable to parse network address, %w", err)
	}

	if err := n.transport.Listen(*addr); err != nil {
		return err
	}
	if addr.Port == 0 {
		// if the port we have from config.P2p.ListenAdress is 0,
		// it means the port was selected when doing net.Listen (using autoselect on the kernel).
		// fix the config variable using the correct address
		na := n.transport.NetAddress()
		n.config.P2P.ListenAddress = na.DialString()
	}

	n.isListening = true

	if n.config.Mempool.WalEnabled() {
		n.mempool.InitWAL() // no need to have the mempool wal during tests
	}

	// Start the switch (the P2P server).
	err = n.sw.Start()
	if err != nil {
		return err
	}

	// If early start, wait for genesis time now (RPC+P2P already running).
	if n.earlyStart {
		now := tmtime.Now()
		if genTime.After(now) {
			n.Logger.Info("RPC+P2P running. Waiting for genesis time to start consensus...", "genTime", genTime, "sleep", genTime.Sub(now))
			time.Sleep(genTime.Sub(now))
		}
	}

	return nil
}

// OnStop stops the Node. It implements service.Service.
func (n *Node) OnStop() {
	n.BaseService.OnStop()

	n.Logger.Info("Stopping Node")

	// Fist close the private validator
	if err := n.privValidator.Close(); err != nil {
		n.Logger.Error("Error closing private validator", "err", err)
	}

	// Stop the node p2p transport
	if err := n.transport.Close(); err != nil {
		n.Logger.Error("unable to gracefully close transport", "err", err)
	}

	// Stop the reactors before the services that receive their events: a
	// block finished during the stop fires events, and an event fired after
	// the event switch stops panics on the event store's closed channel.
	// Block sync first, which waits for its block or flush point to finish:
	// the p2p switch stops reactors in no fixed order, and a consensus
	// reactor stopped before it would leave consensus startable.
	if n.bcReactor.IsRunning() {
		if err := n.bcReactor.Stop(); err != nil {
			n.Logger.Error("unable to gracefully stop the blockchain reactor", "err", err)
		}
	}
	if err := n.sw.Stop(); err != nil {
		n.Logger.Error("unable to gracefully close switch", "err", err)
	}

	// Stop the RPC environment (tears down the txDispatcher) before the
	// event switch so its listenRoutine exits via its own Quit channel
	// instead of racing evsw.Quit().
	if n.rpcEnv != nil {
		_ = n.rpcEnv.Stop()
	}

	// Stop the non-reactor services
	n.evsw.Stop()
	n.eventStoreService.Stop()

	// stop mempool WAL
	if n.config.Mempool.WalEnabled() {
		n.mempool.CloseWAL()
	}

	n.isListening = false

	// finally stop the listeners / external services
	for _, l := range n.rpcListeners {
		n.Logger.Info("Closing rpc listener", "listener", l)
		if err := l.Close(); err != nil {
			n.Logger.Error("Error closing listener", "listener", l, "err", err)
		}
	}
}

// Ready signals that the node is ready by returning a blocking channel. This channel is closed when the node receives its first block.
func (n *Node) Ready() <-chan struct{} {
	return n.firstBlockSignal
}

// configureRPC builds the per-node RPC Environment used by this node's
// RPC handlers and by Local clients that don't need a network connection.
func (n *Node) configureRPC() {
	n.rpcEnv = &rpccore.Environment{
		ProxyAppQuery: n.proxyApp.Query(),
		StateDB:       n.stateDB,
		BlockStore:    n.blockStore,
		Consensus:     n.consensusState,
		P2PPeers:      n.sw,
		P2PTransport:  n,
		PubKey:        n.privValidator.PubKey(),
		GenDoc:        n.genesisDoc,
		EventSwitch:   n.evsw,
		Mempool:       n.mempool,
		GetFastSync:   n.consensusReactor.FastSync,
		Logger:        n.Logger.With("module", "rpc"),
		Config:        *n.config.RPC,
		QueryRunsCode: n.queryRunsCode,
	}
}

// RPCEnvironment returns the per-node RPC Environment. It is populated by
// configureRPC during OnStart and is nil before the node has started.
// rpc/client.NewLocal needs this to dispatch handler calls without going
// over the network.
func (n *Node) RPCEnvironment() *rpccore.Environment {
	return n.rpcEnv
}

func (n *Node) startRPC() (listeners []net.Listener, err error) {
	defer func() {
		if err != nil {
			// Close all the created listeners on any error, instead of
			// leaking them: https://github.com/gnolang/gno/issues/3639
			for _, ln := range listeners {
				ln.Close()
			}
		}
	}()

	listenAddrs := splitAndTrimEmpty(n.config.RPC.ListenAddress, ",", " ")

	config := rpcserver.DefaultConfig()
	config.MaxBodyBytes = n.config.RPC.MaxBodyBytes
	config.MaxHeaderBytes = n.config.RPC.MaxHeaderBytes
	config.MaxOpenConnections = n.config.RPC.MaxOpenConnections
	config.IdleTimeout = n.config.RPC.IdleTimeout
	// If necessary adjust global WriteTimeout to ensure it's greater than
	// TimeoutBroadcastTxCommit.
	// See https://github.com/tendermint/tendermint/issues/3435
	if config.WriteTimeout <= n.config.RPC.TimeoutBroadcastTxCommit {
		config.WriteTimeout = n.config.RPC.TimeoutBroadcastTxCommit + 1*time.Second
	}

	routes := n.rpcEnv.Routes(n.config.RPC.Unsafe)

	// we may expose the rpc over both a unix and tcp socket
	var rebuildAddresses bool
	listeners = make([]net.Listener, 0, len(listenAddrs))
	for _, listenAddr := range listenAddrs {
		mux := http.NewServeMux()
		rpcLogger := n.Logger.With("module", "rpc-server")
		wmLogger := rpcLogger.With("protocol", "websocket")
		wm := rpcserver.NewWebsocketManager(routes,
			rpcserver.OnDisconnect(func(remoteAddr string) {
				// any cleanup...
				// (we used to unsubscribe from all event subscriptions)
			}),
			rpcserver.ReadLimit(config.MaxBodyBytes),
			rpcserver.MaxBatchRequests(n.config.RPC.MaxBatchRequests),
		)
		wm.SetLogger(wmLogger)
		mux.HandleFunc("/websocket", wm.WebsocketHandler)
		rpcserver.RegisterRPCFuncs(mux, routes, rpcLogger, n.config.RPC.MaxBatchRequests)
		if strings.HasPrefix(listenAddr, "tcp://") && strings.HasSuffix(listenAddr, ":0") {
			rebuildAddresses = true
		}
		listener, err := rpcserver.Listen(
			listenAddr,
			config,
		)
		if err != nil {
			return nil, err
		}

		var rootHandler http.Handler = mux
		if n.config.RPC.IsCorsEnabled() {
			corsMiddleware := cors.New(cors.Options{
				AllowedOrigins: n.config.RPC.CORSAllowedOrigins,
				AllowedMethods: n.config.RPC.CORSAllowedMethods,
				AllowedHeaders: n.config.RPC.CORSAllowedHeaders,
			})
			rootHandler = corsMiddleware.Handler(mux)
		}
		if n.config.RPC.IsTLSEnabled() {
			go rpcserver.StartHTTPAndTLSServer(
				listener,
				rootHandler,
				n.config.RPC.CertFile(),
				n.config.RPC.KeyFile(),
				rpcLogger,
				config,
			)
		} else {
			go rpcserver.StartHTTPServer(
				listener,
				rootHandler,
				rpcLogger,
				config,
			)
		}

		listeners = append(listeners, listener)
	}
	if rebuildAddresses {
		n.config.RPC.ListenAddress = joinListenerAddresses(listeners)
	}

	return listeners, nil
}

func joinListenerAddresses(ll []net.Listener) string {
	sl := make([]string, len(ll))
	for i, l := range ll {
		sl[i] = l.Addr().Network() + "://" + l.Addr().String()
	}
	return strings.Join(sl, ",")
}

// Switch returns the Node's Switch.
func (n *Node) Switch() *p2p.MultiplexSwitch {
	return n.sw
}

// EventSwitch returns the node's EventSwitch.
func (n *Node) EventSwitch() events.EventSwitch {
	return n.evsw
}

// BlockStore returns the Node's BlockStore.
func (n *Node) BlockStore() *store.BlockStore {
	return n.blockStore
}

// ConsensusState returns the Node's ConsensusState.
func (n *Node) ConsensusState() *cs.ConsensusState {
	return n.consensusState
}

// ConsensusReactor returns the Node's ConsensusReactor.
func (n *Node) ConsensusReactor() *cs.ConsensusReactor {
	return n.consensusReactor
}

// MempoolReactor returns the Node's mempool reactor.
func (n *Node) MempoolReactor() *mempl.Reactor {
	return n.mempoolReactor
}

// Mempool returns the Node's mempool.
func (n *Node) Mempool() mempl.Mempool {
	return n.mempool
}

// PrivValidator returns the Node's PrivValidator.
// XXX: for convenience only!
func (n *Node) PrivValidator() types.PrivValidator {
	return n.privValidator
}

// GenesisDoc returns the Node's GenesisDoc.
func (n *Node) GenesisDoc() *types.GenesisDoc {
	return n.genesisDoc
}

// ProxyApp returns the Node's AppConns, representing its connections to the ABCI application.
func (n *Node) ProxyApp() appconn.AppConns {
	return n.proxyApp
}

// Config returns the Node's config.
func (n *Node) Config() *cfg.Config {
	return n.config
}

// ------------------------------------------------------------------------------

func (n *Node) Listeners() []string {
	return []string{
		fmt.Sprintf("Listener(@%v)", n.config.P2P.ExternalAddress),
	}
}

func (n *Node) IsListening() bool {
	return n.isListening
}

// NodeInfo returns the Node's Info from the Switch.
func (n *Node) NodeInfo() p2pTypes.NodeInfo {
	return n.nodeInfo
}

func makeNodeInfo(
	config *cfg.Config,
	nodeKey *p2pTypes.NodeKey,
	txEventStore eventstore.TxEventStore,
	genDoc *types.GenesisDoc,
	state sm.State,
) (p2pTypes.NodeInfo, error) {
	txIndexerStatus := eventstore.StatusOff
	if txEventStore.GetType() != null.EventStoreType {
		txIndexerStatus = eventstore.StatusOn
	}

	bcChannel := bc.BlockchainChannel
	vset := version.VersionSet
	vset.Set(verset.VersionInfo{
		Name:    "app",
		Version: state.AppVersion,
	})

	nodeInfo := p2pTypes.NodeInfo{
		VersionSet: vset,
		NetAddress: nil, // The shared address depends on the configuration
		Network:    genDoc.ChainID,
		Version:    version.Version,
		Channels: []byte{
			bcChannel,
			cs.StateChannel, cs.DataChannel, cs.VoteChannel, cs.VoteSetBitsChannel,
			mempl.MempoolChannel,
		},
		Moniker: config.Moniker,
		Other: p2pTypes.NodeInfoOther{
			TxIndex:    txIndexerStatus,
			RPCAddress: config.RPC.ListenAddress,
		},
	}

	// Make sure the discovery channel is shared with peers
	// in case peer discovery is enabled
	if config.P2P.PeerExchange {
		nodeInfo.Channels = append(nodeInfo.Channels, discovery.Channel)
	}

	// Grab the supplied listen address.
	// This address needs to be valid, but it can be unspecified.
	// If the listen address is unspecified (port / IP unbound),
	// then this address cannot be used by peers for dialing
	addr, err := p2pTypes.NewNetAddressFromString(
		p2pTypes.NetAddressString(nodeKey.ID(), config.P2P.ListenAddress),
	)
	if err != nil {
		return p2pTypes.NodeInfo{}, fmt.Errorf("unable to parse network address, %w", err)
	}

	// Use the transport listen address as the advertised address
	nodeInfo.NetAddress = addr

	// Prepare the advertised dial address (if any)
	// for the node, which other peers can use to dial
	if config.P2P.ExternalAddress != "" {
		addr, err = p2pTypes.NewNetAddressFromString(
			p2pTypes.NetAddressString(
				nodeKey.ID(),
				config.P2P.ExternalAddress,
			),
		)
		if err != nil {
			return p2pTypes.NodeInfo{}, fmt.Errorf("invalid p2p external address: %w", err)
		}

		nodeInfo.NetAddress = addr
	}

	// Validate the node info
	if err := nodeInfo.Validate(); err != nil {
		return p2pTypes.NodeInfo{}, fmt.Errorf("unable to validate node info, %w", err)
	}

	return nodeInfo, nil
}

// ------------------------------------------------------------------------------

var genesisDocKey = []byte("genesisDoc")

// LoadStateFromDBOrGenesisDocProvider attempts to load the state from the
// database, or creates one using the given genesisDocProvider and persists the
// result to the database. On success this also returns the genesis doc loaded
// through the given provider.
//
// AppState is intentionally not persisted in the state DB (it can be huge —
// hundreds of MB on real-world genesis files — and may carry types that the
// codec cannot encode, such as on-disk-backed handles). The DB copy is an
// audit trail for ChainID / Validators / GenesisTime / AppHash. Whenever the
// loaded doc has no AppState attached, the provider is re-invoked to supply
// it. AppState is only consumed at appBlockHeight==0 (see
// consensus/replay.go ReplayBlocks), so this re-derivation is cheap and safe
// — beyond that height the field is unused.
func LoadStateFromDBOrGenesisDocProvider(stateDB dbm.DB, genesisDocProvider GenesisDocProvider) (sm.State, *types.GenesisDoc, error) {
	genDoc, err := loadGenesisDoc(stateDB)
	if err != nil && !goerrors.Is(err, errGenesisDocNotFound) {
		// A read error is not an absence: taken as one, the file's doc would
		// replace the persisted one past the chain identity checks below.
		return sm.State{}, nil, err
	}
	if err != nil {
		genDoc, err = genesisDocProvider()
		if err != nil {
			return sm.State{}, nil, err
		}
		// Validated before the save: persisted, a doc with no chain id would
		// fail every later boot on the chain id check, whatever the file says.
		if err := genDoc.ValidateAndComplete(); err != nil {
			return sm.State{}, nil, fmt.Errorf("error in genesis file: %w", err)
		}
		if err := saveGenesisDoc(stateDB, genDoc); err != nil {
			return sm.State{}, nil, err
		}
	} else if genDoc.AppState == nil {
		freshDoc, perr := genesisDocProvider()
		if perr != nil {
			return sm.State{}, nil, perr
		}
		// Verify the fresh genesis matches what the DB persisted. An operator
		// pointing the node at a different genesis.json between boots would
		// otherwise pair the DB's chain metadata (chain A) with the fresh
		// AppState (chain B), silently corrupting state at appBlockHeight==0.
		if freshDoc.ChainID != genDoc.ChainID {
			return sm.State{}, nil, fmt.Errorf(
				"genesis chain id mismatch between persisted state (%q) and source genesis (%q): the genesis file backing this data dir has changed",
				genDoc.ChainID, freshDoc.ChainID)
		}
		if !bytes.Equal(freshDoc.AppHash, genDoc.AppHash) {
			return sm.State{}, nil, fmt.Errorf(
				"genesis app_hash mismatch between persisted state (%X) and source genesis (%X): the genesis file backing this data dir has changed",
				genDoc.AppHash, freshDoc.AppHash)
		}
		// Same chain, so the remaining doc fields are safe to refresh. Before
		// the genesis is applied nothing is committed, so a corrected genesis
		// file replaces the persisted doc and state record outright.
		applied, aerr := genesisApplied(stateDB)
		if aerr != nil {
			return sm.State{}, nil, aerr
		}
		if !applied {
			return resetToGenesisDoc(stateDB, freshDoc)
		}
		genDoc.AppState = freshDoc.AppState
	}
	state, err := sm.LoadStateFromDBOrGenesisDoc(stateDB, genDoc)
	if err != nil {
		return sm.State{}, nil, err
	}
	return state, genDoc, nil
}

// genesisApplied reports whether InitChain succeeded for this data dir:
// ReplayBlocks saves the height-0 ABCI responses only then, and never prunes
// them. A read error is returned, never taken as "not applied".
func genesisApplied(stateDB dbm.DB) (bool, error) {
	ok, err := stateDB.Has(sm.CalcABCIResponsesKey(0))
	if err != nil {
		return false, fmt.Errorf("probing genesis ABCI responses: %w", err)
	}
	return ok, nil
}

// resetToGenesisDoc makes genDoc authoritative, replacing the persisted doc and
// rebuilding the state record from it. Only valid before the genesis is
// applied: the stale records then include the InitialHeight alignment
// ReplayBlocks writes before calling InitChain, and booting a corrected genesis
// against the old heights is exactly what this undoes.
func resetToGenesisDoc(stateDB dbm.DB, genDoc *types.GenesisDoc) (sm.State, *types.GenesisDoc, error) {
	state, err := sm.MakeGenesisState(genDoc)
	if err != nil {
		return sm.State{}, nil, err
	}
	if err := saveGenesisDoc(stateDB, genDoc); err != nil {
		return sm.State{}, nil, err
	}
	sm.SaveState(stateDB, state)
	return state, genDoc, nil
}

var errGenesisDocNotFound = goerrors.New("genesis doc not found")

// panics if failed to unmarshal bytes
func loadGenesisDoc(db dbm.DB) (*types.GenesisDoc, error) {
	b, err := db.Get(genesisDocKey)
	if err != nil {
		return nil, fmt.Errorf("error while getting Genesis doc: %w", err)
	}
	if len(b) == 0 {
		return nil, errGenesisDocNotFound
	}
	var genDoc *types.GenesisDoc
	err = amino.UnmarshalJSON(b, &genDoc)
	if err != nil {
		panic(fmt.Sprintf("Failed to load genesis doc due to unmarshaling error: %v (bytes: %X)", err, b))
	}
	return genDoc, nil
}

// panics if failed to marshal the given genesis document, and returns the write error.
// AppState is dropped before persisting (see LoadStateFromDBOrGenesisDocProvider).
func saveGenesisDoc(db dbm.DB, genDoc *types.GenesisDoc) error {
	stripped := *genDoc
	stripped.AppState = nil
	b, err := amino.MarshalJSON(&stripped)
	if err != nil {
		panic(fmt.Sprintf("Failed to save genesis doc due to marshaling error: %v", err))
	}
	return db.SetSync(genesisDocKey, b)
}

// splitAndTrimEmpty slices s into all subslices separated by sep and returns a
// slice of the string s with all leading and trailing Unicode code points
// contained in cutset removed. If sep is empty, SplitAndTrim splits after each
// UTF-8 sequence. First part is equivalent to strings.SplitN with a count of
// -1.  also filter out empty strings, only return non-empty strings.
func splitAndTrimEmpty(s, sep, cutset string) []string {
	if s == "" {
		return []string{}
	}

	spl := strings.Split(s, sep)
	nonEmptyStrings := make([]string, 0, len(spl))
	for i := range spl {
		element := strings.Trim(spl[i], cutset)
		if element != "" {
			nonEmptyStrings = append(nonEmptyStrings, element)
		}
	}
	return nonEmptyStrings
}
