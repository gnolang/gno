package gnoland

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	bft "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/events"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	sdkparams "github.com/gnolang/gno/tm2/pkg/sdk/params"
	"github.com/gnolang/gno/tm2/pkg/store"
)

// UpgradeInfoFile is the name of the post-halt handoff file, written in the
// node's data directory once a governance halt height is durably committed.
const UpgradeInfoFile = "upgrade-info.json"

// UpgradeInfoVersion is the format version of [UpgradeInfo] this binary writes.
const UpgradeInfoVersion = 1

// UpgradeInfo is the post-halt handoff a process supervising gnoland reads to
// learn that the chain halted at a governance halt height, and which binary
// version the next block needs.
//
// The file states a fact about block HaltHeight: the node never deletes it, and
// rewrites it at startup only if it is missing while the committed height is
// still HaltHeight. A supervisor tracks which handoffs it has acted on itself.
type UpgradeInfo struct {
	// Version is the format version, [UpgradeInfoVersion].
	Version int `json:"version"`
	// ChainID is the chain the halt belongs to.
	ChainID string `json:"chain_id"`
	// HaltHeight is the last block committed before the halt.
	HaltHeight int64 `json:"halt_height"`
	// HaltMinVersion is the minimum binary version governance set for block
	// HaltHeight+1. It is empty for a halt that sets no floor.
	HaltMinVersion string `json:"halt_min_version"`
}

// ReadUpgradeInfo reads the post-halt handoff file at path. It returns an error
// for a format version it does not know.
func ReadUpgradeInfo(path string) (UpgradeInfo, error) {
	var info UpgradeInfo
	bz, err := os.ReadFile(path)
	if err != nil {
		return info, err
	}
	if err := json.Unmarshal(bz, &info); err != nil {
		return info, fmt.Errorf("parsing %s: %w", path, err)
	}
	if info.Version != UpgradeInfoVersion {
		return info, fmt.Errorf("%s: unsupported format version %d", path, info.Version)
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
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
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
}

// listen registers the writer on the node's event switch. EventNewBlock for a
// block fires only once the block's app state and the node's state record are
// on disk, at the tip and in block sync (where FlushPoint writes them first).
func (w *upgradeInfoWriter) listen(evsw events.EventSwitch) {
	evsw.AddListener("gnoland-upgrade-info", func(ev events.Event) {
		nb, ok := ev.(bft.EventNewBlock)
		if !ok || nb.Block == nil {
			return
		}
		w.onCommitted(nb.Block.Height, nb.Block.ChainID)
	})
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
		Version:        UpgradeInfoVersion,
		ChainID:        chainID,
		HaltHeight:     haltHeight,
		HaltMinVersion: minVersion,
	})
}

// recoverMissing rewrites the handoff at startup when the committed height is
// the governance halt height and the file is missing: the node may have stopped
// between committing the halt height and writing the file, or replayed across
// it in the handshake, which fires no events.
func (w *upgradeInfoWriter) recoverMissing() {
	chainID := w.app.LastBlockChainID()
	haltHeight, minVersion := w.haltParams(chainID)
	// Equality, not >=: halt params stay set after the upgrade.
	if haltHeight <= 0 || w.app.LastBlockHeight() != haltHeight {
		return
	}
	if _, err := os.Stat(w.path); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			w.logger.Error("Cannot check the upgrade info file", "path", w.path, "err", err)
		}
		return
	}
	w.write(UpgradeInfo{
		Version:        UpgradeInfoVersion,
		ChainID:        chainID,
		HaltHeight:     haltHeight,
		HaltMinVersion: minVersion,
	})
}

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
		w.logger.Error("Cannot write the upgrade info file",
			"path", w.path, "halt_height", info.HaltHeight, "err", err)
		return
	}
	w.logger.Info("Wrote the upgrade info file",
		"path", w.path, "halt_height", info.HaltHeight, "halt_min_version", info.HaltMinVersion)
}
