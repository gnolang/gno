package gnoland

import (
	"fmt"
	"strings"

	"golang.org/x/mod/semver"

	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	sdkparams "github.com/gnolang/gno/tm2/pkg/sdk/params"
	"github.com/gnolang/gno/tm2/pkg/store"
	tmver "github.com/gnolang/gno/tm2/pkg/version"
)

const (
	nodeParamHaltHeight     = "node:p:halt_height"
	nodeParamHaltMinVersion = "node:p:halt_min_version"

	// Valset keys live under the "valset" submodule of the node module.
	// Keep in sync with examples/gno.land/r/sys/params/valset.gno.
	//
	//   dirty    flag set by realm; EndBlocker clears after applying.
	//   proposed v0's full target valset.
	//   current  chain-managed: the set that becomes active at H+2 once
	//            the most recent EndBlock's updates apply. NOT the set
	//            actively signing the current block.
	//
	// Each "proposed"/"current" entry has the form
	// "<bech32-pubkey>:<decimal-power>".
	valsetDirtyPath    = "node:valset:dirty"
	valsetProposedPath = "node:valset:proposed"
	valsetCurrentPath  = "node:valset:current"

	// pubkey_types: chain-managed mirror of the consensus-params validator allow-list, so realms can read it.
	valsetPubKeyTypesPath = "node:valset:pubkey_types"

	// maxValsetEntries caps len(valset:proposed) at WillSetParam time.
	// v0 enforces 40 at proposal-creation; this is defense-in-depth at
	// 2.5x to protect against future writers that bypass v0's cap.
	maxValsetEntries = 100
)

// internalWriteCtxKey marks chain-internal writes (InitChainer,
// EndBlocker). User-routed writes (governance proposals via the
// generic params factories) carry no such value.
type internalWriteCtxKey struct{}

// nodeParamsKeeper implements a minimal ParamfulKeeper for the "node" module.
// It validates node-level parameters set through governance proposals.
type nodeParamsKeeper struct {
	// requireFlushPoint, if set, is called when a delivered block writes a
	// halt param (BaseApp.RequireFlushPoint): the binary started after the
	// halt reads the halt params from the disk, so a block sync that holds
	// its writes must write them from the block that scheduled the halt.
	requireFlushPoint func()
	// prmk reads valset:current for the valset:proposed dry run.
	prmk sdkparams.ParamsKeeperI
}

// WillSetParam validates node parameters before they are written to the params store.
func (k nodeParamsKeeper) WillSetParam(ctx sdk.Context, key string, value any) {
	switch key {
	case "p:halt_height":
		h, ok := value.(int64)
		if !ok {
			panic(fmt.Sprintf("halt_height must be an int64, got %T", value))
		}
		if h < 0 {
			panic(fmt.Sprintf("halt_height must be non-negative, got %d", h))
		}
		// Reject halt heights that are in the past or present.
		// h == 0 is the cancel sentinel and is always allowed.
		// safeBlockHeight handles genesis/test contexts where the block header may not be set.
		if curHeight := safeBlockHeight(ctx); h > 0 && curHeight > 0 && h <= curHeight {
			panic(fmt.Sprintf("halt_height %d must be greater than the current block height %d", h, curHeight))
		}
		k.haltParamWritten(ctx)
	case "p:halt_min_version":
		_, ok := value.(string)
		if !ok {
			panic(fmt.Sprintf("halt_min_version must be a string, got %T", value))
		}
		k.haltParamWritten(ctx)
	case "p:halt_image":
		// Data for operators and their tooling: no node reads it, so it
		// needs no flush point.
		s, ok := value.(string)
		if !ok {
			panic(fmt.Sprintf("halt_image must be a string, got %T", value))
		}
		if s != "" {
			if _, err := parseHaltArtifact(s); err != nil {
				panic(fmt.Sprintf("invalid halt_image %q: %v", s, err))
			}
		}
	case "p:halt_binaries":
		list, ok := value.([]string)
		if !ok {
			panic(fmt.Sprintf("halt_binaries must be []string, got %T", value))
		}
		if err := validateHaltBinaries(list); err != nil {
			panic(fmt.Sprintf("invalid halt_binaries: %v", err))
		}
	case "valset:dirty":
		// Just type-check; the bool value is opaque.
		// Note: dirty has no ctx-sentinel gate because the realm side
		// is gated by assertValsetCaller in r/sys/params/valset.gno;
		// dirty is bool-typed only and not safety-critical on its own.
		if _, ok := value.(bool); !ok {
			panic(fmt.Sprintf("valset:dirty must be a bool, got %T", value))
		}
	case "valset:proposed":
		// Validate each "<pubkey>:<power>" entry on write so a bad realm
		// can't seed garbage that EndBlocker has to recover from.
		entries, ok := value.([]string)
		if !ok {
			panic(fmt.Sprintf("valset:proposed must be []string, got %T", value))
		}
		if len(entries) > maxValsetEntries {
			panic(fmt.Sprintf("valset:proposed too long: %d > %d", len(entries), maxValsetEntries))
		}
		updates, err := abci.ParseValidatorUpdates(entries)
		if err != nil {
			panic(fmt.Sprintf("invalid valset:proposed: %v", err))
		}
		// A small-order key can never sign (VerifyBytes rejects it); with
		// enough power it would halt the chain. Removal (power 0) stays
		// allowed, so one already in the set can still be dropped. Not in
		// ParseValidatorUpdate: valset:current and EndBlocker parse with it
		// too, and must still read a set that already holds such a key.
		// A repeated address passes the dry run, since UpdatesFrom keeps one
		// entry per address, but once stored it turns off liveValset and so
		// every later dry run.
		seen := make(map[string]bool, len(updates))
		for i, u := range updates {
			if ed, ok := u.PubKey.(ed25519.PubKeyEd25519); ok && u.Power > 0 && ed.IsSmallOrder() {
				panic(fmt.Sprintf("invalid valset:proposed: entry %d has a small-order ed25519 pubkey", i))
			}
			addr := u.Address.String()
			if seen[addr] {
				panic(fmt.Sprintf("invalid valset:proposed: entry %d repeats address %s", i, addr))
			}
			seen[addr] = true
		}
		// EndBlocker drops a refused proposal whole, with every other valset
		// write of the block in it; refusing here fails only this tx.
		currentSet := loadValsetCurrent(ctx, k.prmk)
		if err := dryRunValsetDiff(currentSet, currentSet.UpdatesFrom(updates)); err != nil {
			panic(fmt.Sprintf("valset:proposed would fail consensus apply: %v", err))
		}
	case "valset:current":
		// Chain-only key. Use type-assertion idiom (codebase
		// convention; sdk/auth/params.go:204 etc.) rather than `!= true`,
		// which works but is non-idiomatic.
		v, _ := ctx.Value(internalWriteCtxKey{}).(bool)
		if !v {
			panic("valset:current is chain-managed; not writable via params")
		}
		entries, ok := value.([]string)
		if !ok {
			panic(fmt.Sprintf("valset:current must be []string, got %T", value))
		}
		if _, err := abci.ParseValidatorUpdates(entries); err != nil {
			panic(fmt.Sprintf("invalid valset:current (chain-internal corruption): %v", err))
		}
	case "valset:pubkey_types":
		// Chain-only mirror; reject user-routed writes (like valset:current).
		v, _ := ctx.Value(internalWriteCtxKey{}).(bool)
		if !v {
			panic("valset:pubkey_types is chain-managed; not writable via params")
		}
		if _, ok := value.([]string); !ok {
			panic(fmt.Sprintf("valset:pubkey_types must be []string, got %T", value))
		}
	default:
		if strings.HasPrefix(key, "p:") {
			panic(fmt.Sprintf("unknown node param key: %q", key))
		}
		if strings.HasPrefix(key, "valset:") {
			panic(fmt.Sprintf("unknown valset key: %q", key))
		}
	}
}

// Bounds on the artifact keys. A release publishes a handful of platforms and
// short version tags; the bounds keep what a proposal can write small, and
// small enough for the set_halt event that NewSetHaltWithArtifactsRequest
// emits: chain.Emit refuses an attribute longer than 4096 bytes, and 16
// binaries at the longest entry (16+1+16+1+64+1+71 bytes) join to 2735.
// Keep in sync with examples/gno.land/r/sys/params/halt.gno, and give any rule
// changed here or in parseHaltArtifact and validateHaltBinaries a case in
// node_params_halt_artifacts_test.go, which the realm's tests share.
const (
	maxHaltBinaries        = 16
	maxHaltVersionLen      = 64
	maxHaltPlatformPartLen = 16
)

// parseHaltArtifact checks an artifact reference "vX.Y.Z@sha256:<64 hex>" and
// returns its version. The version is part of the value so that a reader can
// tell whether the reference belongs to the current halt_min_version: a later
// halt that rewrites only halt_min_version to another version leaves an older
// reference behind, and that reference must not pass for the new release's.
//
// The version must be a release tag exactly as pushed, vMAJOR.MINOR.PATCH with
// an optional pre-release: no build metadata, and not betanet's retired
// chain/gnolandX.Y shape, which no published image or binary carries.
func parseHaltArtifact(ref string) (string, error) {
	version, digest, found := strings.Cut(ref, "@")
	if !found {
		return "", fmt.Errorf("want vX.Y.Z@sha256:<hex>")
	}
	if len(version) > maxHaltVersionLen {
		return "", fmt.Errorf("version longer than %d bytes", maxHaltVersionLen)
	}
	if canon, ok := parseReleaseVersion(version); !ok || canon != version || strings.HasPrefix(version, legacyChainPrefix) {
		return "", fmt.Errorf("version %q is not a release tag vMAJOR.MINOR.PATCH[-PRERELEASE]", version)
	}
	hexPart, ok := strings.CutPrefix(digest, "sha256:")
	if !ok {
		return "", fmt.Errorf("digest %q: want the sha256 algorithm", digest)
	}
	if len(hexPart) != 64 {
		return "", fmt.Errorf("digest %q must have 64 hex characters", digest)
	}
	for _, c := range hexPart {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", fmt.Errorf("digest %q must be lowercase hex", digest)
		}
	}
	return version, nil
}

// validateHaltBinaries checks halt_binaries: one "<os>/<arch>=<artifact>"
// entry per platform, every artifact naming the same version, since the list
// describes one release. An empty list clears the key.
func validateHaltBinaries(list []string) error {
	if len(list) > maxHaltBinaries {
		return fmt.Errorf("%d entries, at most %d", len(list), maxHaltBinaries)
	}
	seen := make(map[string]bool, len(list))
	var version string
	for _, entry := range list {
		platform, ref, found := strings.Cut(entry, "=")
		if !found {
			return fmt.Errorf("entry %q: want <os>/<arch>=vX.Y.Z@sha256:<hex>", entry)
		}
		if len(platform) > 2*maxHaltPlatformPartLen+1 {
			return fmt.Errorf("platform longer than %d bytes", 2*maxHaltPlatformPartLen+1)
		}
		goos, goarch, found := strings.Cut(platform, "/")
		if !found || !isPlatformPart(goos) || !isPlatformPart(goarch) {
			return fmt.Errorf("entry %q: platform must be <os>/<arch>, each 1 to %d lowercase letters and digits", entry, maxHaltPlatformPartLen)
		}
		if seen[platform] {
			return fmt.Errorf("entry %q: platform %s listed twice", entry, platform)
		}
		seen[platform] = true
		v, err := parseHaltArtifact(ref)
		if err != nil {
			return fmt.Errorf("entry %q: %w", entry, err)
		}
		if version == "" {
			version = v
		} else if v != version {
			return fmt.Errorf("entry %q: version %s differs from %s", entry, v, version)
		}
	}
	return nil
}

func isPlatformPart(s string) bool {
	if s == "" || len(s) > maxHaltPlatformPartLen {
		return false
	}
	for _, c := range s {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// haltParamWritten asks for a flush point after a delivered block that writes
// a valid halt param (see requireFlushPoint); CheckTx and Simulate write none.
func (k nodeParamsKeeper) haltParamWritten(ctx sdk.Context) {
	if k.requireFlushPoint != nil && ctx.Mode() == sdk.RunTxModeDeliver {
		k.requireFlushPoint()
	}
}

// checkNodeStartupParams reads halt-related params from the committed state and verifies:
//  1. The running binary meets the minimum version requirement set by governance.
//  2. A new (upgraded) binary is not started before the chain has actually halted.
//
// skipUpgradeHeight, if non-zero, skips all upgrade checks at that specific height.
func checkNodeStartupParams(prmk sdkparams.ParamsKeeperI, ms store.MultiStore, lastBlockHeight, skipUpgradeHeight int64) error {
	// Build a minimal read-only context with just the multistore and a placeholder chain ID.
	// We only need store access to read params; no block execution context is required.
	ctx := sdk.Context{}.WithMultiStore(ms).WithChainID("_")

	var haltHeight int64
	prmk.GetInt64(ctx, nodeParamHaltHeight, &haltHeight)

	var minVersion string
	prmk.GetString(ctx, nodeParamHaltMinVersion, &minVersion)

	// Nothing to check if no governance halt is configured.
	if haltHeight == 0 || minVersion == "" {
		return nil
	}

	// Allow skipping upgrade checks at a specific height (e.g., validator already migrated).
	if skipUpgradeHeight > 0 && skipUpgradeHeight == haltHeight {
		return nil
	}

	binaryVersion := tmver.Version

	// Check 1: Prevent old binaries from resuming after a halt.
	if lastBlockHeight >= haltHeight {
		if !meetsMinVersion(binaryVersion, minVersion) {
			return fmt.Errorf(
				"binary version %q does not meet the minimum version %q required by governance; "+
					"please upgrade to a compatible binary before restarting",
				binaryVersion, minVersion,
			)
		}
		return nil
	}

	// Check 2: Prevent new (upgraded) binaries from running before the halt height.
	// Any binary that meets the minimum version is rejected until the halt occurs.
	if meetsMinVersion(binaryVersion, minVersion) {
		return fmt.Errorf(
			"binary version %q is an upgrade intended for halt height %d, "+
				"but the chain is at height %d; please use the previous binary until the halt, "+
				"or set skip_upgrade_height = %d in config.toml if you have already migrated",
			binaryVersion, haltHeight, lastBlockHeight, haltHeight,
		)
	}

	return nil
}

// atUpgradeHalt reports whether the node is booting at a governance halt
// that names a version: halt_height is set, the last committed block is that
// height, and halt_min_version is set. Only such a boot may add state the new
// binary needs (see VMKeeper.AtUpgradeHalt). The chain halts after committing
// halt_height, so every node upgrading in place boots with that last height,
// and halt_min_version keeps old binaries from resuming past it.
func atUpgradeHalt(prmk sdkparams.ParamsKeeperI, ms store.MultiStore, lastBlockHeight int64) bool {
	ctx := sdk.Context{}.WithMultiStore(ms).WithChainID("_")
	var haltHeight int64
	prmk.GetInt64(ctx, nodeParamHaltHeight, &haltHeight)
	var minVersion string
	prmk.GetString(ctx, nodeParamHaltMinVersion, &minVersion)
	return haltHeight > 0 && lastBlockHeight == haltHeight && minVersion != ""
}

// safeBlockHeight returns ctx.BlockHeight() or 0 if the context has no block header.
// This handles genesis and test contexts where the header may not be initialized.
func safeBlockHeight(ctx sdk.Context) (h int64) {
	defer func() { recover() }() //nolint:errcheck
	return ctx.BlockHeight()
}

// meetsMinVersion reports whether binaryVersion satisfies the minVersion requirement.
//
// Two release-tag shapes are understood, ordered against each other as a single
// line (see RELEASING.md):
//
//	vMAJOR.MINOR.PATCH        the current shape, e.g. "v1.2.0"
//	chain/gnolandMAJOR.MINOR  betanet's retired shape, e.g. "chain/gnoland1.1"
//
// Anything else does not parse: "develop" (a plain `go build`),
// "master.3335+bc43a5fb7" (an off-tag `make` build), or an un-numbered chain tag
// such as "chain/mainnet". A binary whose version does not parse satisfies no
// floor, which is the intended outcome — an ad-hoc build must not pass an
// upgrade gate.
//
// A minVersion that does not parse is the dangerous case, and the reason this
// function takes shapes rather than one: it degrades to byte equality, so the
// correctly-upgraded binary is refused alongside the stale ones and the chain
// cannot restart at all. Governance must name a parseable release tag; the
// release tooling in misc/release refuses to emit a proposal that does not.
func meetsMinVersion(binaryVersion, minVersion string) bool {
	if minVersion == "" {
		return true
	}

	bv, bOK := parseReleaseVersion(binaryVersion)
	mv, mOK := parseReleaseVersion(minVersion)

	if bOK && mOK {
		return semver.Compare(bv, mv) >= 0
	}

	// Fall back to exact match if versions are not in the recognized format.
	return binaryVersion == minVersion
}

// legacyChainPrefix is betanet's tag shape. It is frozen: chain/gnoland1.0 and
// chain/gnoland1.1 are the only two tags that ever used it, and they are the
// version strings compiled into the binaries that ran that chain.
const legacyChainPrefix = "chain/gnoland"

// parseReleaseVersion normalises a release tag into a canonical semver string,
// which semver.Compare then orders. Betanet's two-component shape is widened to
// its equivalent vMAJOR.MINOR.0 so that both shapes live on one line.
//
// Deferring to golang.org/x/mod/semver rather than splitting on dots is what
// makes the awkward cases come out right: numeric pre-release identifiers order
// numerically (rc.10 outranks rc.9, which plain string comparison inverts), and
// leading zeros, signed components and a dangling "-" are rejected instead of
// being coerced into a version that is not the tag anyone pushed.
func parseReleaseVersion(v string) (string, bool) {
	if rest, ok := strings.CutPrefix(v, legacyChainPrefix); ok {
		major, minor, found := strings.Cut(rest, ".")
		if !found {
			return "", false
		}
		v = "v" + major + "." + minor + ".0"
	}

	if !semver.IsValid(v) {
		return "", false
	}
	// Build metadata takes no part in ordering, so drop it before comparing:
	// "v1.2.0+abc" and "v1.2.0" are the same version.
	v = strings.TrimSuffix(v, semver.Build(v))
	// IsValid also accepts "v1" and "v1.2"; a release tag names all three
	// components. Canonical fills the missing ones in, so requiring it to be a
	// no-op pins the shape to exactly vMAJOR.MINOR.PATCH[-PRERELEASE].
	if semver.Canonical(v) != v {
		return "", false
	}
	return v, true
}
