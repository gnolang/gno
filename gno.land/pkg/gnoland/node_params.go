package gnoland

import (
	"fmt"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	bft "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/sdk/auth"
	sdkparams "github.com/gnolang/gno/tm2/pkg/sdk/params"
	"github.com/gnolang/gno/tm2/pkg/store"
	tmver "github.com/gnolang/gno/tm2/pkg/version"
)

const (
	nodeParamValidatorPubKeyTypes = "node:p:validator_pubkey_types"
	nodeParamHaltHeight           = "node:p:halt_height"
	nodeParamHaltMinVersion       = "node:p:halt_min_version"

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
	case "p:validator_pubkey_types":
		urls, ok := value.([]string)
		if !ok {
			panic(fmt.Sprintf("validator_pubkey_types must be []string, got %T", value))
		}
		if len(urls) == 0 {
			return // Clear the request.
		}
		if err := bft.ValidateValidatorPubKeyTypeURLs(urls); err != nil {
			panic(err.Error())
		}
		// InitChain seeds current with the fork-time set before replaying history.
		if auth.IsGenesisReplay(ctx) {
			return
		}
		validators := loadValsetCurrent(ctx, k.prmk)
		var dirty bool
		k.prmk.GetBool(ctx, valsetDirtyPath, &dirty)
		if dirty {
			var entries []string
			k.prmk.GetStrings(ctx, valsetProposedPath, &entries)
			proposed, err := abci.ParseValidatorUpdates(entries)
			if err != nil {
				panic(fmt.Sprintf("invalid valset:proposed: %v", err))
			}
			validators = append(validators, proposed...)
		}
		if u, found := firstExcludedValidator(urls, validators); found {
			panic(fmt.Sprintf("validator_pubkey_types excludes live validator %s", u.Address))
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
			if u.Power > 0 {
				if err := bft.ValidateConsensusPubKey(u.PubKey); err != nil {
					panic(fmt.Sprintf("invalid valset:proposed: entry %d: %v", i, err))
				}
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
		diff := currentSet.UpdatesFrom(updates)
		if !auth.IsGenesisReplay(ctx) {
			checkProposed := func(urls []string) {
				if u, found := firstExcludedValidator(urls, diff); found {
					panic(fmt.Sprintf("validator_pubkey_types excludes proposed validator %s", u.Address))
				}
			}
			if cp := ctx.ConsensusParams(); cp != nil && cp.Validator != nil {
				checkProposed(cp.Validator.PubKeyTypeURLs)
			}
			var requested []string
			k.prmk.GetStrings(ctx.WithGasMeter(nil), nodeParamValidatorPubKeyTypes, &requested)
			checkProposed(requested)
		}
		if err := dryRunValsetDiff(currentSet, diff); err != nil {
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

// An empty allow-list imposes no key-type restriction.
func firstExcludedValidator(urls []string, updates abci.ValidatorUpdates) (abci.ValidatorUpdate, bool) {
	if len(urls) > 0 {
		for _, u := range updates {
			if u.Power > 0 && !slices.Contains(urls, amino.GetTypeURL(u.PubKey)) {
				return u, true
			}
		}
	}
	return abci.ValidatorUpdate{}, false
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
