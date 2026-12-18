package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoland"
	"github.com/gnolang/gno/gno.land/pkg/gnoland/ugnot"
	"github.com/gnolang/gno/gno.land/pkg/log"
	"github.com/gnolang/gno/gnovm/pkg/gnoenv"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/bft/config"
	"github.com/gnolang/gno/tm2/pkg/bft/node"
	"github.com/gnolang/gno/tm2/pkg/bft/privval"
	bft "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/commands"
	dbm "github.com/gnolang/gno/tm2/pkg/db"
	"github.com/gnolang/gno/tm2/pkg/events"
	osm "github.com/gnolang/gno/tm2/pkg/os"
	p2pTypes "github.com/gnolang/gno/tm2/pkg/p2p/types"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/telemetry"
	"go.uber.org/zap/zapcore"
)

const defaultNodeDir = "gnoland-data"

var errMissingGenesis = errors.New("missing genesis.json")

var errLazyTmkmsListener = errors.New(
	"-lazy cannot derive a genesis in tmkms_listener mode: tmkms holds the validator key " +
		"and signs only votes/proposals, so the validator pubkey is not locally available. " +
		"Provide an explicit genesis.json (see the gnogenesis tool) and start without -lazy")

var startGraphic = strings.ReplaceAll(`
                    __             __
  ___ ____  ___    / /__ ____  ___/ /
 / _ '/ _ \/ _ \_ / / _ '/ _ \/ _  /
 \_, /_//_/\___(_)_/\_,_/_//_/\_,_/
/___/
`, "'", "`")

// Keep in sync with contribs/gnogenesis/internal/txs/txs_add_packages.go
var genesisDeployFee = std.NewFee(50000, std.MustParseCoin(ugnot.ValueString(1)))

type startCfg struct {
	gnoRootDir                 string // TODO: remove as part of https://github.com/gnolang/gno/issues/1952
	skipFailingGenesisTxs      bool   // TODO: remove as part of https://github.com/gnolang/gno/issues/1952
	skipGenesisSigVerification bool   // TODO: remove as part of https://github.com/gnolang/gno/issues/1952
	genesisBalancesFile        string // TODO: remove as part of https://github.com/gnolang/gno/issues/1952
	genesisTxsFile             string // TODO: remove as part of https://github.com/gnolang/gno/issues/1952
	genesisRemote              string // TODO: remove as part of https://github.com/gnolang/gno/issues/1952
	genesisFile                string
	chainID                    string
	dataDir                    string
	lazyInit                   bool

	logLevel   string
	logFormat  string
	earlyStart bool

	migrate bool // run in-place block-replay migration before starting
}

func newStartCmd(io commands.IO) *commands.Command {
	cfg := &startCfg{}

	return commands.NewCommand(
		commands.Metadata{
			Name:       "start",
			ShortUsage: "start [flags]",
			ShortHelp:  "starts the Gnoland blockchain node",
			LongHelp:   "Starts the Gnoland blockchain node, with accompanying setup",
		},
		cfg,
		func(ctx context.Context, _ []string) error {
			return execStart(ctx, cfg, io)
		},
	)
}

func (c *startCfg) RegisterFlags(fs *flag.FlagSet) {
	fs.BoolVar(
		&c.skipFailingGenesisTxs,
		"skip-failing-genesis-txs",
		false,
		"don't panic when replaying invalid genesis txs",
	)

	fs.BoolVar(
		&c.skipGenesisSigVerification,
		"skip-genesis-sig-verification",
		false,
		"don't panic when replaying invalidly signed genesis txs",
	)

	fs.StringVar(
		&c.genesisBalancesFile,
		"genesis-balances-file",
		"",
		"initial distribution file, for -lazy (default <gnoroot-dir>/gno.land/genesis/genesis_balances.txt)",
	)

	fs.StringVar(
		&c.genesisTxsFile,
		"genesis-txs-file",
		"",
		"initial txs to replay",
	)

	fs.StringVar(
		&c.genesisFile,
		"genesis",
		"genesis.json",
		"the path to the genesis.json",
	)

	fs.StringVar(
		&c.chainID,
		"chainid",
		"dev",
		"the ID of the chain",
	)

	fs.StringVar(
		&c.gnoRootDir,
		"gnoroot-dir",
		"",
		"the root directory of the gno repository, where -lazy reads the examples (default $GNOROOT, else guessed with go list)",
	)

	fs.StringVar(
		&c.dataDir,
		"data-dir",
		defaultNodeDir,
		"the path to the node's data directory",
	)

	fs.StringVar(
		&c.genesisRemote,
		"genesis-remote",
		"localhost:26657",
		"replacement for '%%REMOTE%%' in genesis",
	)

	fs.StringVar(
		&c.logLevel,
		"log-level",
		zapcore.DebugLevel.String(),
		"log level for the gnoland node (debug, info, warn, error)",
	)

	fs.StringVar(
		&c.logFormat,
		"log-format",
		log.ConsoleFormat.String(),
		"log format for the gnoland node",
	)

	fs.BoolVar(
		&c.lazyInit,
		"lazy",
		false,
		"flag indicating if lazy init is enabled. Generates the node secrets, configuration, and genesis.json",
	)

	fs.BoolVar(
		&c.earlyStart,
		"x-early-start",
		false,
		"[experimental] start RPC and P2P before genesis time, deferring only consensus",
	)

	fs.BoolVar(
		&c.migrate,
		"migrate",
		false,
		"run an in-place block-replay migration before starting the node; "+
			"replays all historical blocks with the current binary to rebuild the app state",
	)
}

func execStart(ctx context.Context, c *startCfg, io commands.IO) error {
	// Get the absolute path to the node's data directory
	nodeDir, err := filepath.Abs(c.dataDir)
	if err != nil {
		return fmt.Errorf("unable to get absolute path for data directory, %w", err)
	}

	// Get the absolute path to the node's genesis.json
	genesisPath, err := filepath.Abs(c.genesisFile)
	if err != nil {
		return fmt.Errorf("unable to get absolute path for the genesis.json, %w", err)
	}

	// Initialize the logger
	zapLogger, err := log.InitializeZapLogger(io.Out(), c.logLevel, c.logFormat)
	if err != nil {
		return fmt.Errorf("unable to initialize zap logger, %w", err)
	}

	defer func() {
		// Sync the logger before exiting
		_ = zapLogger.Sync()
	}()

	// Wrap the zap logger
	logger := log.ZapLoggerToSlog(zapLogger)

	if c.lazyInit {
		if err := lazyInitNodeDir(io, nodeDir); err != nil {
			return fmt.Errorf("unable to lazy-init the node directory, %w", err)
		}
	}

	// Load the configuration
	cfg, err := config.LoadConfig(nodeDir)
	if err != nil {
		return fmt.Errorf("%s, %w", tryConfigInit, err)
	}

	// Check if the genesis.json exists
	if !osm.FileExists(genesisPath) {
		if !c.lazyInit {
			return errMissingGenesis
		}

		// tmkms_listener mode keeps the validator key in tmkms (it signs only
		// votes/proposals), so the validator pubkey isn't locally available to
		// seed a genesis validator set. Without this guard NewSignerFromConfig
		// silently falls back to the local key and the node would come up as a
		// non-validator. Fail loud and point at an explicit genesis instead.
		if cfg.Consensus.PrivValidator.TmkmsListener.IsEnabled() {
			return errLazyTmkmsListener
		}

		// Get the node key for signer init
		nodeKey, err := p2pTypes.LoadOrMakeNodeKey(cfg.NodeKeyFile())
		if err != nil {
			return fmt.Errorf("unable to load or make node key, %w", err)
		}

		// Init the signer based on the config
		signer, err := privval.NewSignerFromConfig(ctx, cfg.Consensus.PrivValidator, nodeKey.PrivKey, logger)
		if err != nil {
			return fmt.Errorf("unable to instantiate signer based on config: %w", err)
		}

		// Init a new genesis.json
		if err := lazyInitGenesis(io, c, genesisPath, signer); err != nil {
			return fmt.Errorf("unable to initialize genesis.json, %w", err)
		}

		// Close the signer
		signer.Close()
	}

	// Initialize telemetry
	if err := telemetry.Init(*cfg.Telemetry); err != nil {
		return fmt.Errorf("unable to initialize telemetry, %w", err)
	}

	defer telemetry.Shutdown()

	// Print the starting graphic
	if c.logFormat != string(log.JSONFormat) {
		io.Println(startGraphic)
	}

	// Create a top-level shared event switch
	evsw := events.NewEventSwitch()

	// Run in-place block-replay migration if requested.
	// This must happen before the app is started so the migration can replace
	// the application database while no one holds it open.
	if c.migrate {
		migCfg := gnoland.MigrationConfig{
			DataRootDir: nodeDir,
			GenesisPath: genesisPath,
			DBBackend:   dbm.BackendType(cfg.DBBackend),
			NewApp: func(db dbm.DB) (abci.Application, error) {
				appOpts := &gnoland.AppOptions{
					DB:          db,
					Logger:      logger,
					EventSwitch: evsw,
					InitChainerConfig: gnoland.InitChainerConfig{
						GenesisTxResultHandler: gnoland.PanicOnFailingTxResultHandler,
						StdlibDir:              filepath.Join(c.gnoRootDir, "gnovm", "stdlibs"),
					},
					MinGasPrices:               cfg.Application.MinGasPrices,
					SkipGenesisSigVerification: c.skipGenesisSigVerification,
					PruneStrategy:              cfg.Application.PruneStrategy,
				}
				return gnoland.NewAppWithOptions(appOpts)
			},
			Logger: logger,
		}
		if err := gnoland.RunInPlaceMigration(migCfg); err != nil {
			return fmt.Errorf("in-place migration failed: %w", err)
		}
	}

	// Create application and node
	cfg.LocalApp, err = gnoland.NewApp(
		nodeDir,
		gnoland.GenesisAppConfig{
			SkipFailingTxs:      c.skipFailingGenesisTxs,
			SkipSigVerification: c.skipGenesisSigVerification,
		},
		cfg.Application,
		evsw,
		logger,
		cfg.BaseConfig.SkipUpgradeHeight,
	)
	if err != nil {
		return fmt.Errorf("unable to create the Gnoland app, %w", err)
	}

	// Apply halt height from config to the application
	if cfg.BaseConfig.HaltHeight > 0 {
		if baseApp, ok := cfg.LocalApp.(*sdk.BaseApp); ok {
			baseApp.SetHaltHeight(uint64(cfg.BaseConfig.HaltHeight))
			logger.Info("Halt height configured", "height", cfg.BaseConfig.HaltHeight)
		}
	}

	// Create a default node, with the given setup
	opts := []node.Option{}
	if c.earlyStart {
		opts = append(opts, node.WithEarlyStart())
	}
	// Stream the genesis file through an on-disk cache so peak memory stays
	// bounded on multi-hundred-MB genesis files. The cache lives next to the
	// chain DB so its lifetime tracks the node data directory.
	genesisCacheRoot := filepath.Join(cfg.DBDir(), "genesis-cache")
	genesisProvider := gnoland.StreamingGenesisProvider(genesisPath, genesisCacheRoot, logger)
	gnoNode, err := node.DefaultNewNodeWithGenesisProvider(cfg, genesisProvider, evsw, logger, opts...)
	if err != nil {
		return fmt.Errorf("unable to create the Gnoland node, %w", err)
	}

	// Start the node (async)
	if err := gnoNode.Start(); err != nil {
		return fmt.Errorf("unable to start the Gnoland node, %w", err)
	}

	// Wait for the exit signal
	<-ctx.Done()

	if !gnoNode.IsRunning() {
		return nil
	}

	// Gracefully stop the gno node
	if err := gnoNode.Stop(); err != nil {
		return fmt.Errorf("unable to gracefully stop the Gnoland node, %w", err)
	}

	// Gracefully stop the app
	if err = cfg.LocalApp.Close(); err != nil {
		return fmt.Errorf("unable to gracefully close the Gnoland application: %w", err)
	}

	return nil
}

// lazyInitNodeDir initializes new secrets, and a default configuration
// in the given node directory, if not present
func lazyInitNodeDir(io commands.IO, nodeDir string) error {
	var (
		configPath  = constructConfigPath(nodeDir)
		secretsPath = constructSecretsPath(nodeDir)
	)

	// Check if the configuration already exists
	if !osm.FileExists(configPath) {
		// Create the gnoland config options
		cfg := &configInitCfg{
			configCfg: configCfg{
				configPath: constructConfigPath(nodeDir),
			},
		}

		// Run gnoland config init
		if err := execConfigInit(cfg, io); err != nil {
			return fmt.Errorf("unable to initialize config, %w", err)
		}

		io.Printfln("WARN: Initialized default node config at %q", filepath.Dir(cfg.configPath))
		io.Println()
	}

	// Create the gnoland secrets options
	secrets := &secretsInitCfg{
		commonAllCfg: commonAllCfg{
			dataDir: secretsPath,
		},
		forceOverwrite: false, // existing secrets shouldn't be pruned
	}

	// Run gnoland secrets init
	err := execSecretsInit(secrets, []string{}, io)
	if err == nil {
		io.Printfln("WARN: Initialized default node secrets at %q", secrets.dataDir)

		return nil
	}

	// Check if the error is valid
	if errors.Is(err, errOverwriteNotEnabled) {
		// No new secrets were generated
		return nil
	}

	return fmt.Errorf("unable to initialize secrets, %w", err)
}

// lazyInitGenesis a new genesis.json file, with a single validator
func lazyInitGenesis(
	io commands.IO,
	c *startCfg,
	genesisPath string,
	signer gnoland.GenesisSigner,
) error {
	// Check if the genesis.json is present
	if osm.FileExists(genesisPath) {
		return nil
	}

	// Generate the new genesis.json file
	if err := generateGenesisFile(genesisPath, signer, c); err != nil {
		return fmt.Errorf("unable to generate genesis file, %w", err)
	}

	io.Printfln("WARN: Initialized genesis.json at %q", genesisPath)

	return nil
}

func generateGenesisFile(genesisFile string, signer gnoland.GenesisSigner, c *startCfg) error {
	var (
		pubKey = signer.PubKey()
		// There is an active constraint for gno.land transactions:
		//
		// All transaction messages' (MsgSend, MsgAddPkg...) "author" field,
		// specific to the message type ("creator", "sender"...), must match
		// the signature address contained in the transaction itself.
		// This means that if MsgSend is originating from address A,
		// the owner of the private key for address A needs to sign the transaction
		// containing the message. Every message in a transaction needs to
		// originate from the same account that signed the transaction
		txSender = pubKey.Address()
	)

	gen := &bft.GenesisDoc{}
	gen.GenesisTime = time.Now()
	gen.ChainID = c.chainID
	gen.ConsensusParams = abci.ConsensusParams{
		Block: &abci.BlockParams{
			// TODO: update limits.
			MaxTxBytes:   1_000_000,     // 1MB,
			MaxDataBytes: 2_000_000,     // 2MB,
			MaxGas:       3_000_000_000, // 3B gas
			TimeIotaMS:   100,           // 100ms
		},
	}

	gen.Validators = []bft.GenesisValidator{
		{
			Address: pubKey.Address(),
			PubKey:  pubKey,
			Power:   10,
			Name:    "testvalidator",
		},
	}

	// Locate the gno repository, which a derived genesis is built from: only
	// here, so that a node started from a given genesis needs no checkout.
	gnoRootDir := c.gnoRootDir
	if gnoRootDir == "" {
		var err error
		if gnoRootDir, err = gnoenv.GuessRootDir(); err != nil {
			return fmt.Errorf("deriving a genesis needs the gno repository: set -gnoroot-dir or GNOROOT, or provide a genesis: %w", err)
		}
	}

	// Load balances files
	balancesFile := c.genesisBalancesFile
	if balancesFile == "" {
		balancesFile = filepath.Join(gnoRootDir, "gno.land", "genesis", "genesis_balances.txt")
	}
	balances, err := gnoland.LoadGenesisBalancesFile(balancesFile)
	if err != nil {
		return fmt.Errorf("unable to load genesis balances file %q: %w", balancesFile, err)
	}

	// Load examples folder
	examplesDir := filepath.Join(gnoRootDir, "examples")
	pkgsTxs, err := gnoland.LoadPackagesFromDir(examplesDir, txSender, genesisDeployFee)
	if err != nil {
		return fmt.Errorf("unable to load examples folder: %w", err)
	}

	// Load Genesis TXs
	var genesisTxs []gnoland.TxWithMetadata

	if c.genesisTxsFile != "" {
		genesisTxs, err = gnoland.LoadGenesisTxsFile(c.genesisTxsFile, c.chainID, c.genesisRemote)
		if err != nil {
			return fmt.Errorf("unable to load genesis txs file: %w", err)
		}
	}

	genesisTxs = append(pkgsTxs, genesisTxs...)

	// Sign genesis transactions, with the default key (test1)
	if err = gnoland.SignGenesisTxs(genesisTxs, signer, c.chainID); err != nil {
		return fmt.Errorf("unable to sign genesis txs: %w", err)
	}

	// Make sure the genesis transaction author has sufficient
	// balance to cover transaction deployments in genesis.
	//
	// During the init-chainer process, the account that authors the
	// genesis transactions needs to have a sufficient balance
	// to cover outstanding transaction costs.
	// Since the cost can't be estimated upfront at this point, the balance
	// set is an arbitrary value based on a "best guess" basis.
	// There should be a larger discussion if genesis transactions should consume gas, at all
	deployerBalance := int64(len(genesisTxs)) * 2_100_000 // ~2.1 GNOT per tx
	balances.Set(txSender, std.NewCoins(std.NewCoin("ugnot", deployerBalance)))

	// Construct genesis AppState.
	defaultGenState := gnoland.DefaultGenState()
	defaultGenState.Balances = balances.List()
	defaultGenState.Txs = genesisTxs
	gen.AppState = defaultGenState

	// Write genesis state
	if err := gen.SaveAs(genesisFile); err != nil {
		return fmt.Errorf("unable to write genesis file %q: %w", genesisFile, err)
	}

	return nil
}
