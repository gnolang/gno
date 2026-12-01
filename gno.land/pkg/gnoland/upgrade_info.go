package gnoland

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	cstypes "github.com/gnolang/gno/tm2/pkg/bft/consensus/types"
	bft "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/events"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	sdkparams "github.com/gnolang/gno/tm2/pkg/sdk/params"
	"github.com/gnolang/gno/tm2/pkg/store"
)

// UpgradeInfoFile is the name of the post-halt handoff file, written in the
// node's data directory once a governance halt height is durably committed.
const UpgradeInfoFile = "upgrade-info.json"

// UpgradeInfoSchemaVersion is the schema version of [UpgradeInfo] this binary
// writes. Adding an optional field that a reader can safely ignore keeps the
// same schema version, so a reader ignores fields it does not know. A change
// that breaks existing readers (a field removed, renamed or given another
// meaning), or a new field a reader must understand to act safely (one that
// cancels or restricts the upgrade), raises it.
const UpgradeInfoSchemaVersion = 1

// UpgradeInfo is the post-halt handoff a process supervising gnoland reads to
// learn that the chain halted at a governance halt height, and the minimum
// binary version governance set for the next block.
//
// The file states a fact about block HaltHeight: the node never deletes it, and
// rewrites it at startup if it is missing or stale while the committed height is
// still HaltHeight. A supervisor tracks which handoffs it has acted on itself;
// deleting the file does not mark it consumed, since the node may write it again.
//
// HaltMinVersion is copied from chain state as governance set it. A supervisor
// that builds a path or selects a binary from it validates it first.
type UpgradeInfo struct {
	// SchemaVersion is the file's schema version, [UpgradeInfoSchemaVersion].
	// It is not a binary or release version.
	SchemaVersion int `json:"schema_version"`
	// ChainID is the chain the halt belongs to.
	ChainID string `json:"chain_id"`
	// HaltHeight is the last block committed before the halt.
	HaltHeight int64 `json:"halt_height"`
	// HaltMinVersion is the minimum binary version governance set for block
	// HaltHeight+1: a floor, so a later patch release also meets it. It is
	// empty for a halt that sets no floor.
	HaltMinVersion string `json:"halt_min_version"`
}

// ReadUpgradeInfo reads the post-halt handoff file at path. It ignores fields it
// does not know, and returns an error for a schema version it does not know and
// for a file without a chain ID or a positive halt height.
func ReadUpgradeInfo(path string) (UpgradeInfo, error) {
	var info UpgradeInfo
	bz, err := os.ReadFile(path)
	if err != nil {
		return info, err
	}
	if err := json.Unmarshal(bz, &info); err != nil {
		return info, fmt.Errorf("parsing %s: %w", path, err)
	}
	if info.SchemaVersion != UpgradeInfoSchemaVersion {
		return info, fmt.Errorf("%s: unsupported schema version %d", path, info.SchemaVersion)
	}
	if info.ChainID == "" || info.HaltHeight <= 0 {
		return info, fmt.Errorf("%s: missing chain_id or halt_height", path)
	}
	return info, nil
}

// writeUpgradeInfo writes info to path atomically: a reader sees either no file
// or the complete one, and the file survives a power cut once this returns.
func writeUpgradeInfo(path string, info UpgradeInfo) (err error) {
	bz, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	bz = append(bz, '\n')

	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, tempPattern(path))
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()

	if err = tmp.Chmod(0o644); err != nil {
		return err
	}
	if _, err = tmp.Write(bz); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	// Sync the directory so the rename itself is on disk.
	return syncDir(dir)
}

// tempPattern is the os.CreateTemp pattern of the temporary files that
// writeUpgradeInfo renames to path.
func tempPattern(path string) string {
	return tempPrefix(path) + "*" + tempSuffix
}

const tempSuffix = ".tmp"

func tempPrefix(path string) string {
	return "." + filepath.Base(path) + "."
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// haltParamsReader is the part of the app the handoff writer reads.
type haltParamsReader interface {
	LastBlockHeight() int64
	LastBlockChainID() string
	HaltHeight() uint64
	GetCacheMultiStore() store.MultiStore
}

// upgradeInfoWriter writes the post-halt handoff for a governance halt. It never
// panics and never changes what the node does: a failed write is logged, and
// the node halts as it would without it.
type upgradeInfoWriter struct {
	path   string
	app    haltParamsReader
	prmk   sdkparams.ParamsKeeperI
	logger *slog.Logger

	written atomic.Int64 // halt height of the last file this process wrote
}

// listen registers the writer on the node's event switch. Both events fire on
// the goroutine that runs the blocks.
//
//   - EventNewBlock for a block fires only once the block's app state and the
//     node's state record are on disk, at the tip and in block sync (where
//     FlushPoint writes them first).
//   - EventNewRound covers a handshake that replayed the halt height without
//     events: the app replayed it with ExecCommitBlock, after the node's state
//     record for it was on disk, and consensus then starts a round above it.
func (w *upgradeInfoWriter) listen(evsw events.EventSwitch) {
	evsw.AddListener("gnoland-upgrade-info", func(ev events.Event) {
		switch ev := ev.(type) {
		case bft.EventNewBlock:
			if ev.Block != nil {
				w.onCommitted(ev.Block.Height, ev.Block.ChainID)
			}
		case cstypes.EventNewRound:
			w.onNewRound()
		}
	})
}

// onNewRound writes the handoff if the app sits at the armed halt height and
// this process has not written it yet.
func (w *upgradeInfoWriter) onNewRound() {
	armed := int64(w.app.HaltHeight())
	if armed <= 0 || w.written.Load() == armed || w.app.LastBlockHeight() != armed {
		return
	}
	w.onCommitted(armed, w.app.LastBlockChainID())
}

// onCommitted writes the handoff when height is the governance halt height that
// the EndBlocker armed.
func (w *upgradeInfoWriter) onCommitted(height int64, chainID string) {
	// Cheap check first: the EndBlocker arms the app's halt height at H.
	if height <= 0 || w.app.HaltHeight() != uint64(height) {
		return
	}
	haltHeight, minVersion := w.haltParams(chainID)
	if haltHeight != height {
		return // halt_height from config.toml, not a governance halt
	}
	w.write(UpgradeInfo{
		SchemaVersion:  UpgradeInfoSchemaVersion,
		ChainID:        chainID,
		HaltHeight:     haltHeight,
		HaltMinVersion: minVersion,
	})
}

// recoverAtStartup writes the handoff at startup when the committed app height
// is the governance halt height and the file does not already describe this
// halt: the node may have stopped between committing the halt height and
// writing the file, and a file left from an earlier halt is replaced.
func (w *upgradeInfoWriter) recoverAtStartup() {
	w.removeTempFiles()

	chainID := w.app.LastBlockChainID()
	haltHeight, minVersion := w.haltParams(chainID)
	// Equality, not >=: halt params stay set after the upgrade.
	if haltHeight <= 0 || w.app.LastBlockHeight() != haltHeight {
		return
	}
	want := UpgradeInfo{
		SchemaVersion:  UpgradeInfoSchemaVersion,
		ChainID:        chainID,
		HaltHeight:     haltHeight,
		HaltMinVersion: minVersion,
	}
	// got == want compares every field: a field added later that is a slice or
	// a map needs a comparison of its own here.
	got, err := ReadUpgradeInfo(w.path)
	switch {
	case err == nil && got == want:
		w.written.Store(haltHeight)
		return
	case err != nil && got.SchemaVersion > UpgradeInfoSchemaVersion &&
		got.ChainID == want.ChainID && got.HaltHeight == want.HaltHeight &&
		got.HaltMinVersion == want.HaltMinVersion:
		// A newer binary wrote this halt's file in a schema this one does not
		// know: keep it rather than replace it with less.
		w.written.Store(haltHeight)
		return
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		w.logger.Info("Replacing an unreadable upgrade info file", "path", w.path, "err", err)
	case err == nil:
		w.logger.Info("Replacing the upgrade info file of another halt",
			"path", w.path, "halt_height", got.HaltHeight)
	}
	w.write(want)
}

// removeTempFiles removes temporary files a stop during writeUpgradeInfo left.
func (w *upgradeInfoWriter) removeTempFiles() {
	// Match names, not a glob: the directory may contain glob metacharacters.
	dir := filepath.Dir(w.path)
	entries, _ := os.ReadDir(dir)
	prefix := tempPrefix(w.path)
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || len(name) <= len(prefix)+len(tempSuffix) ||
			!strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, tempSuffix) {
			continue
		}
		f := filepath.Join(dir, name)
		if err := os.Remove(f); err != nil {
			w.logger.Error("Cannot remove a temporary upgrade info file", "path", f, "err", err)
		}
	}
}

// haltParams reads the governance halt params from committed state.
//
// TODO: gnolang/gno#6511 adds readHaltParams in node_params.go, which reads the
// same two keys; whichever PR merges second reuses the other's helper.
func (w *upgradeInfoWriter) haltParams(chainID string) (haltHeight int64, minVersion string) {
	if chainID == "" {
		chainID = "_" // sdk.Context needs one; reading params does not use it
	}
	ctx := sdk.Context{}.WithMultiStore(w.app.GetCacheMultiStore()).WithChainID(chainID)
	w.prmk.GetInt64(ctx, nodeParamHaltHeight, &haltHeight)
	w.prmk.GetString(ctx, nodeParamHaltMinVersion, &minVersion)
	return haltHeight, minVersion
}

func (w *upgradeInfoWriter) write(info UpgradeInfo) {
	if err := writeUpgradeInfo(w.path, info); err != nil {
		w.logger.Error("Cannot write or sync the upgrade info file",
			"path", w.path, "halt_height", info.HaltHeight, "err", err)
		return
	}
	w.written.Store(info.HaltHeight)
	w.logger.Info("Wrote the upgrade info file",
		"path", w.path, "halt_height", info.HaltHeight, "halt_min_version", info.HaltMinVersion)
}
