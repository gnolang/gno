package gnoland

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	"github.com/gnolang/gno/gnovm/pkg/gnoenv"
	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	cstypes "github.com/gnolang/gno/tm2/pkg/bft/consensus/types"
	bft "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/events"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store"
)

func TestWriteUpgradeInfo(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, UpgradeInfoFile)
	info := UpgradeInfo{SchemaVersion: UpgradeInfoSchemaVersion, ChainID: "test-chain", HaltHeight: 42, HaltMinVersion: "v1.2.0"}

	require.NoError(t, writeUpgradeInfo(path, info))
	got, err := ReadUpgradeInfo(path)
	require.NoError(t, err)
	assert.Equal(t, info, got)

	fi, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), fi.Mode().Perm())

	// An existing file is replaced whole.
	info.HaltHeight = 43
	require.NoError(t, writeUpgradeInfo(path, info))
	got, err = ReadUpgradeInfo(path)
	require.NoError(t, err)
	assert.Equal(t, info, got)

	// No temporary file is left behind.
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, UpgradeInfoFile, entries[0].Name())
}

func TestWriteUpgradeInfoMissingDir(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "missing", UpgradeInfoFile)
	require.Error(t, writeUpgradeInfo(path, UpgradeInfo{SchemaVersion: UpgradeInfoSchemaVersion}))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestReadUpgradeInfo(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	_, err := ReadUpgradeInfo(filepath.Join(dir, "absent.json"))
	require.ErrorIs(t, err, os.ErrNotExist)

	future := filepath.Join(dir, "future.json")
	require.NoError(t, os.WriteFile(future, []byte(`{"schema_version":2,"chain_id":"c","halt_height":1}`), 0o644))
	_, err = ReadUpgradeInfo(future)
	require.ErrorContains(t, err, "unsupported schema version 2")

	// An optional field added later keeps schema version 1: a reader ignores it.
	added := filepath.Join(dir, "added.json")
	require.NoError(t, os.WriteFile(added, []byte(`{"schema_version":1,"chain_id":"c","halt_height":1,"halt_min_version":"v1.2.0","halt_image":"ghcr.io/x@sha256:00"}`), 0o644))
	info, err := ReadUpgradeInfo(added)
	require.NoError(t, err)
	assert.Equal(t, UpgradeInfo{SchemaVersion: 1, ChainID: "c", HaltHeight: 1, HaltMinVersion: "v1.2.0"}, info)

	// A file without schema_version, such as one using a "version" key, is refused.
	unversioned := filepath.Join(dir, "unversioned.json")
	require.NoError(t, os.WriteFile(unversioned, []byte(`{"version":1,"chain_id":"c","halt_height":1}`), 0o644))
	_, err = ReadUpgradeInfo(unversioned)
	require.ErrorContains(t, err, "unsupported schema version 0")

	garbage := filepath.Join(dir, "garbage.json")
	require.NoError(t, os.WriteFile(garbage, []byte(`{"schema_version":`), 0o644))
	_, err = ReadUpgradeInfo(garbage)
	require.Error(t, err)

	empty := filepath.Join(dir, "empty.json")
	require.NoError(t, os.WriteFile(empty, []byte(`{"schema_version":1}`), 0o644))
	_, err = ReadUpgradeInfo(empty)
	require.ErrorContains(t, err, "missing chain_id or halt_height")
}

// fakeHaltApp stands in for the BaseApp the writer reads.
type fakeHaltApp struct {
	height  int64
	chainID string
	armed   uint64
	ms      store.MultiStore
}

func (a fakeHaltApp) LastBlockHeight() int64               { return a.height }
func (a fakeHaltApp) LastBlockChainID() string             { return a.chainID }
func (a fakeHaltApp) HaltHeight() uint64                   { return a.armed }
func (a fakeHaltApp) GetCacheMultiStore() store.MultiStore { return a.ms }

func newTestUpgradeInfoWriter(t *testing.T, app fakeHaltApp, haltHeight int64, minVersion string) *upgradeInfoWriter {
	t.Helper()

	prmk, ms := newTestParamsKeeper(t, haltHeight, minVersion)
	app.ms = ms
	return &upgradeInfoWriter{
		path:   filepath.Join(t.TempDir(), UpgradeInfoFile),
		app:    app,
		prmk:   prmk,
		logger: log.NewTestingLogger(t),
	}
}

func TestUpgradeInfoWriterOnCommitted(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		armed      uint64 // halt height the EndBlocker or config.toml set
		haltHeight int64  // governance halt param
		height     int64  // committed block
		want       bool
	}{
		{name: "governance halt", armed: 10, haltHeight: 10, height: 10, want: true},
		{name: "block before the halt", armed: 0, haltHeight: 10, height: 9},
		{name: "block of another height", armed: 10, haltHeight: 10, height: 11},
		{name: "config halt only", armed: 10, haltHeight: 0, height: 10},
		{name: "config halt before the governance halt", armed: 10, haltHeight: 20, height: 10},
		{name: "no halt", armed: 0, haltHeight: 0, height: 10},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := newTestUpgradeInfoWriter(t, fakeHaltApp{armed: tc.armed}, tc.haltHeight, "v1.2.0")
			w.onCommitted(tc.height, "test-chain")

			got, err := ReadUpgradeInfo(w.path)
			if !tc.want {
				require.ErrorIs(t, err, os.ErrNotExist)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, UpgradeInfo{
				SchemaVersion:  UpgradeInfoSchemaVersion,
				ChainID:        "test-chain",
				HaltHeight:     tc.haltHeight,
				HaltMinVersion: "v1.2.0",
			}, got)
		})
	}
}

func TestUpgradeInfoWriterWriteFailure(t *testing.T) {
	t.Parallel()

	w := newTestUpgradeInfoWriter(t, fakeHaltApp{armed: 10, height: 10, chainID: "test-chain"}, 10, "v1.2.0")
	w.path = filepath.Join(t.TempDir(), "missing", UpgradeInfoFile)

	// A failed write is logged; it never stops the node.
	require.NotPanics(t, func() { w.onCommitted(10, "test-chain") })
	require.NotPanics(t, w.onNewRound)
	require.NotPanics(t, w.recoverAtStartup)
}

func TestUpgradeInfoWriterRecoverAtStartup(t *testing.T) {
	t.Parallel()

	const current = `{"schema_version":1,"chain_id":"test-chain","halt_height":10,"halt_min_version":"v1.2.0"}`
	tests := []struct {
		name       string
		height     int64 // committed app height at startup
		haltHeight int64
		existing   string // file content before startup, "" for none
		wantFile   bool   // a file describing the current halt is expected
		wantKept   bool   // the existing file is expected untouched
	}{
		{name: "missing at the halt height", height: 10, haltHeight: 10, wantFile: true},
		{name: "current at the halt height", height: 10, haltHeight: 10, existing: current, wantFile: true, wantKept: true},
		{name: "earlier halt at the halt height", height: 10, haltHeight: 10, existing: `{"schema_version":1,"chain_id":"test-chain","halt_height":5,"halt_min_version":"v1.1.0"}`, wantFile: true},
		{name: "other chain at the halt height", height: 10, haltHeight: 10, existing: `{"schema_version":1,"chain_id":"other","halt_height":10,"halt_min_version":"v1.2.0"}`, wantFile: true},
		{name: "unreadable at the halt height", height: 10, haltHeight: 10, existing: `{"schema_version":`, wantFile: true},
		{name: "before the halt height", height: 9, haltHeight: 10},
		{name: "after the halt height", height: 11, haltHeight: 10},
		{name: "after the halt height, earlier file kept", height: 11, haltHeight: 10, existing: current, wantFile: true, wantKept: true},
		{name: "no halt", height: 10, haltHeight: 0},
		{name: "same halt with an added field kept", height: 10, haltHeight: 10, existing: `{"schema_version":1,"chain_id":"test-chain","halt_height":10,"halt_min_version":"v1.2.0","halt_image":"x"}`, wantFile: true, wantKept: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := newTestUpgradeInfoWriter(t, fakeHaltApp{height: tc.height, chainID: "test-chain"}, tc.haltHeight, "v1.2.0")
			old := time.Now().Add(-time.Hour).Truncate(time.Second)
			if tc.existing != "" {
				require.NoError(t, os.WriteFile(w.path, []byte(tc.existing), 0o644))
				require.NoError(t, os.Chtimes(w.path, old, old))
			}
			w.recoverAtStartup()

			got, err := ReadUpgradeInfo(w.path)
			if !tc.wantFile {
				require.ErrorIs(t, err, os.ErrNotExist)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, UpgradeInfo{
				SchemaVersion:  UpgradeInfoSchemaVersion,
				ChainID:        "test-chain",
				HaltHeight:     10,
				HaltMinVersion: "v1.2.0",
			}, got)
			fi, err := os.Stat(w.path)
			require.NoError(t, err)
			assert.Equal(t, tc.wantKept, fi.ModTime().Equal(old), "file kept untouched")
		})
	}
}

func TestUpgradeInfoWriterTempFilesInGlobDir(t *testing.T) {
	t.Parallel()

	// A data directory whose name is a glob pattern: only its own leftovers go.
	root := t.TempDir()
	dir := filepath.Join(root, "data*")
	sibling := filepath.Join(root, "data-other")
	require.NoError(t, os.Mkdir(dir, 0o755))
	require.NoError(t, os.Mkdir(sibling, 0o755))
	own := filepath.Join(dir, "."+UpgradeInfoFile+".1.tmp")
	notTemp := filepath.Join(dir, "."+UpgradeInfoFile+".tmp") // os.CreateTemp never writes this name
	require.NoError(t, os.WriteFile(notTemp, nil, 0o644))
	theirs := filepath.Join(sibling, "."+UpgradeInfoFile+".1.tmp")
	require.NoError(t, os.WriteFile(own, nil, 0o644))
	require.NoError(t, os.WriteFile(theirs, nil, 0o644))

	w := newTestUpgradeInfoWriter(t, fakeHaltApp{height: 5}, 0, "")
	w.path = filepath.Join(dir, UpgradeInfoFile)
	w.recoverAtStartup()

	_, err := os.Stat(own)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(theirs)
	require.NoError(t, err, "a temporary file of another directory was removed")
	_, err = os.Stat(notTemp)
	require.NoError(t, err, "a file os.CreateTemp cannot have written was removed")
}

func TestUpgradeInfoWriterKeepsNewerSchema(t *testing.T) {
	t.Parallel()

	newer := `{"schema_version":2,"chain_id":"test-chain","halt_height":10,"halt_min_version":"v1.2.0"}`
	tests := []struct {
		name     string
		existing string
		wantKept bool
	}{
		{name: "same halt", existing: newer, wantKept: true},
		{name: "earlier halt", existing: `{"schema_version":2,"chain_id":"test-chain","halt_height":5}`},
		{name: "other chain", existing: `{"schema_version":2,"chain_id":"other","halt_height":10}`},
		{name: "other floor", existing: `{"schema_version":2,"chain_id":"test-chain","halt_height":10,"halt_min_version":"v9.0.0"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := newTestUpgradeInfoWriter(t, fakeHaltApp{height: 10, chainID: "test-chain"}, 10, "v1.2.0")
			require.NoError(t, os.WriteFile(w.path, []byte(tc.existing), 0o644))

			w.recoverAtStartup()

			bz, err := os.ReadFile(w.path)
			require.NoError(t, err)
			if tc.wantKept {
				assert.Equal(t, tc.existing, string(bz))
				return
			}
			got, err := ReadUpgradeInfo(w.path)
			require.NoError(t, err)
			assert.Equal(t, int64(10), got.HaltHeight)
			assert.Equal(t, "test-chain", got.ChainID)
		})
	}
}

func TestUpgradeInfoWriterRemovesTempFiles(t *testing.T) {
	t.Parallel()

	w := newTestUpgradeInfoWriter(t, fakeHaltApp{height: 5}, 0, "")
	dir := filepath.Dir(w.path)
	leftover := filepath.Join(dir, "."+UpgradeInfoFile+".123.tmp")
	other := filepath.Join(dir, "other.tmp")
	require.NoError(t, os.WriteFile(leftover, []byte("{"), 0o644))
	require.NoError(t, os.WriteFile(other, nil, 0o644))

	w.recoverAtStartup()

	_, err := os.Stat(leftover)
	require.ErrorIs(t, err, os.ErrNotExist, "a temporary file left by a stop was kept")
	_, err = os.Stat(other)
	require.NoError(t, err, "an unrelated file was removed")
}

func TestUpgradeInfoWriterOnNewRound(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		armed  uint64
		height int64 // committed app height when the round starts
		want   bool
	}{
		{name: "app at the armed halt height", armed: 10, height: 10, want: true},
		{name: "app below the armed halt height", armed: 10, height: 9},
		{name: "nothing armed", armed: 0, height: 10},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := newTestUpgradeInfoWriter(t, fakeHaltApp{armed: tc.armed, height: tc.height, chainID: "test-chain"}, 10, "v1.2.0")
			w.onNewRound()

			got, err := ReadUpgradeInfo(w.path)
			if !tc.want {
				require.ErrorIs(t, err, os.ErrNotExist)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "test-chain", got.ChainID)
			assert.Equal(t, int64(10), got.HaltHeight)

			// Later rounds do not write it again.
			require.NoError(t, os.Remove(w.path))
			w.onNewRound()
			_, err = os.Stat(w.path)
			require.ErrorIs(t, err, os.ErrNotExist)
		})
	}
}

func TestUpgradeInfoWriterListen(t *testing.T) {
	t.Parallel()

	w := newTestUpgradeInfoWriter(t, fakeHaltApp{armed: 10}, 10, "v1.2.0")
	evsw := events.NewEventSwitch()
	w.listen(evsw)

	header := bft.Header{ChainID: "test-chain", Height: 10}
	evsw.FireEvent(bft.EventNewBlockHeader{Header: header})
	evsw.FireEvent(bft.EventNewBlock{})
	_, err := os.Stat(w.path)
	require.ErrorIs(t, err, os.ErrNotExist, "an event other than a new block wrote the file")

	evsw.FireEvent(bft.EventNewBlock{Block: &bft.Block{Header: header}})
	got, err := ReadUpgradeInfo(w.path)
	require.NoError(t, err)
	assert.Equal(t, "test-chain", got.ChainID)
	assert.Equal(t, int64(10), got.HaltHeight)
}

// TestUpgradeInfoWriterListenNewRound covers a handshake that replayed the halt
// height without events: the first consensus round writes the file.
func TestUpgradeInfoWriterListenNewRound(t *testing.T) {
	t.Parallel()

	w := newTestUpgradeInfoWriter(t, fakeHaltApp{armed: 10, height: 10, chainID: "test-chain"}, 10, "v1.2.0")
	evsw := events.NewEventSwitch()
	w.listen(evsw)

	evsw.FireEvent(cstypes.EventNewRound{})
	got, err := ReadUpgradeInfo(w.path)
	require.NoError(t, err)
	assert.Equal(t, "test-chain", got.ChainID)
	assert.Equal(t, int64(10), got.HaltHeight)
}

// TestNodeWritesUpgradeInfoAtGovernanceHalt runs a node at the tip through a
// governance halt: the handoff appears once the halt height is committed, the
// node does not commit past it, and a restart with the file missing writes it
// again even though the startup gates refuse the binary.
func TestNodeWritesUpgradeInfoAtGovernanceHalt(t *testing.T) {
	const (
		haltHeight = int64(3)
		minVersion = "v1.99.0" // the test binary ("develop") does not meet it
	)

	td := t.TempDir()
	tmcfg := NewDefaultTMConfig(td)
	pv := bft.NewMockPV()
	pk := pv.PubKey()
	addr := crypto.AddressFromPreimage([]byte("halt-proposer"))

	// A genesis package at the only path allowed to write node params sets
	// the halt, as r/sys/params does through a GovDAO proposal.
	const path = "gno.land/r/sys/params"
	genState := DefaultGenState()
	genState.Balances = []Balance{{Address: addr, Amount: std.Coins{{Denom: "ugnot", Amount: 1e15}}}}
	genState.Txs = []TxWithMetadata{{
		Tx: std.Tx{
			Msgs: []std.Msg{vm.NewMsgAddPackage(addr, path, []*std.MemFile{
				{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(path)},
				{Name: "halt.gno", Body: `package params

import prms "sys/params"

func init() {
	prms.SetSysParamInt64("node", "p", "halt_height", 3)
	prms.SetSysParamString("node", "p", "halt_min_version", "v1.99.0")
}
`},
			})},
			Fee:        std.Fee{GasWanted: 1e8, GasFee: std.Coin{Amount: 1e6, Denom: "ugnot"}},
			Signatures: []std.Signature{{}},
		},
	}}

	genesis := &bft.GenesisDoc{
		GenesisTime:     time.Now(),
		ChainID:         tmcfg.ChainID(),
		ConsensusParams: abci.ConsensusParams{Block: defaultBlockParams()},
		Validators:      []bft.GenesisValidator{{Address: pk.Address(), PubKey: pk, Power: 10, Name: "self"}},
		AppState:        genState,
	}

	upgradeInfoPath := filepath.Join(td, UpgradeInfoFile)
	db := memdb.NewMemDB()
	cfg := &InMemoryNodeConfig{
		PrivValidator:              pv,
		Genesis:                    genesis,
		TMConfig:                   tmcfg,
		DB:                         db,
		SkipGenesisSigVerification: true,
		UpgradeInfoPath:            upgradeInfoPath,
		InitChainerConfig: InitChainerConfig{
			GenesisTxResultHandler: PanicOnFailingTxResultHandler,
			StdlibDir:              filepath.Join(gnoenv.RootDir(), "gnovm", "stdlibs"),
			CacheStdlibLoad:        true,
		},
	}

	n, err := NewInMemoryNode(log.NewTestingLogger(t), cfg)
	require.NoError(t, err)
	require.NoError(t, n.Start())
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			_ = n.Stop() // consensus already failed at the halt
		}
	}
	t.Cleanup(stop)

	want := UpgradeInfo{
		SchemaVersion:  UpgradeInfoSchemaVersion,
		ChainID:        genesis.ChainID,
		HaltHeight:     haltHeight,
		HaltMinVersion: minVersion,
	}
	require.Eventually(t, func() bool {
		got, err := ReadUpgradeInfo(upgradeInfoPath)
		return err == nil && got == want
	}, 30*time.Second, 50*time.Millisecond, "no upgrade info file after the halt height")

	// The halt itself is unchanged: block H+1 may be stored, but nothing
	// above it, and the app stays at H.
	time.Sleep(time.Second)
	assert.LessOrEqual(t, n.BlockStore().Height(), haltHeight+1)
	stop()
	assert.Equal(t, haltHeight, tmcfg.LocalApp.(*sdk.BaseApp).LastBlockHeight(), "the app committed past the halt height")

	// Restart with the file gone, as after a crash between the commit and the
	// write. The startup gates refuse this binary, but the file comes back.
	require.NoError(t, os.Remove(upgradeInfoPath))
	_, err = NewAppWithOptions(&AppOptions{
		DB:                db,
		Logger:            log.NewTestingLogger(t),
		EventSwitch:       events.NewEventSwitch(),
		InitChainerConfig: cfg.InitChainerConfig,
		UpgradeInfoPath:   upgradeInfoPath,
	})
	require.ErrorContains(t, err, "does not meet the minimum version")
	got, err := ReadUpgradeInfo(upgradeInfoPath)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}
