package params

import (
	"strconv"
	"strings"

	"chain"
	prms "sys/params"

	"gno.land/r/gov/dao"
)

const (
	nodeModulePrefix  = "node"
	haltHeightKey     = "halt_height"
	haltMinVersionKey = "halt_min_version"
	haltImageKey      = "halt_image"
	haltBinariesKey   = "halt_binaries"
)

// NewSetHaltRequest creates a GovDAO proposal to halt all chain nodes at the given block height.
// Once approved and executed, nodes will gracefully stop after committing the specified block,
// enabling coordinated chain upgrades.
//
// minVersion, if non-empty, sets the minimum binary version required to resume after the halt.
// Nodes will refuse to restart unless their version satisfies the minimum requirement,
// preventing old binaries from accidentally resuming a chain halted for an upgrade.
// Example: minVersion="v1.3.0" prevents a v1.2.0 binary from resuming.
//
// minVersion must be a release tag the node can parse: vMAJOR.MINOR.PATCH, or
// betanet's retired chain/gnolandMAJOR.MINOR. It is NOT the chain's launch tag —
// naming "chain/mainnet" here parses as nothing, so the comparison degrades to
// byte equality and refuses the upgraded binary alongside the stale ones, leaving
// the chain unable to restart. This function does not check the shape; the release
// tooling does. See RELEASING.md and gno.land/cmd/gnoland/UPGRADES.md, and prefer
// misc/govdao-scripts/set-halt.sh over writing the call by hand.
//
// Use height=0 to cancel a previously scheduled halt.
func NewSetHaltRequest(cur realm, height int64, minVersion string) dao.ProposalRequest {
	callback := func(cur realm) error {
		prms.SetSysParamInt64(nodeModulePrefix, "p", haltHeightKey, height)
		prms.SetSysParamString(nodeModulePrefix, "p", haltMinVersionKey, minVersion)
		chain.Emit("set_halt",
			"height", strconv.FormatInt(height, 10),
			"min_version", minVersion,
		)
		return nil
	}

	var desc string
	if height == 0 {
		desc = "Cancel the scheduled chain halt and clear the minimum version requirement."
	} else {
		desc = "Halt the chain at block " + strconv.FormatInt(height, 10) + "."
		if minVersion != "" {
			desc += " Requires binary version >= " + minVersion + " to resume."
		}
	}

	e := dao.NewSimpleExecutor(0, cur, callback, "")
	return dao.NewProposalRequest("Set node halt height", desc, e)
}

// NewSetHaltWithArtifactsRequest creates a GovDAO proposal like NewSetHaltRequest
// that also records the release the chain resumes with: image is the digest of the
// release's multi-platform image index and binaries the sha256 of each release
// binary, so operators and their tooling can fetch and check the exact artifacts
// before the halt.
//
//	image:    "vX.Y.Z@sha256:<64 hex>"
//	binaries: "<os>/<arch>=vX.Y.Z@sha256:<64 hex>", one per platform
//
// Each value names minVersion, which this function requires: a later halt that
// rewrites only halt_min_version then leaves a value whose version no longer
// matches, and readers ignore it. The node checks the formats when the proposal
// executes; it does not enforce the digests, and its restart gates still use
// minVersion only.
//
// Use height=0 to cancel a scheduled halt: it clears all four keys, and the
// other arguments must then be empty.
func NewSetHaltWithArtifactsRequest(cur realm, height int64, minVersion, image string, binaries []string) dao.ProposalRequest {
	if height == 0 {
		if minVersion != "" || image != "" || len(binaries) != 0 {
			panic("a cancel (height 0) takes no version, image or binaries")
		}
	} else {
		if minVersion == "" {
			panic("artifacts need a minVersion to belong to")
		}
		if image == "" && len(binaries) == 0 {
			panic("no artifacts given: use NewSetHaltRequest")
		}
		if image != "" && !strings.HasPrefix(image, minVersion+"@") {
			panic("image " + image + " does not name version " + minVersion)
		}
		for _, b := range binaries {
			_, ref, _ := strings.Cut(b, "=")
			if !strings.HasPrefix(ref, minVersion+"@") {
				panic("binary " + b + " does not name version " + minVersion)
			}
		}
	}
	// Copy: the caller keeps its slice.
	bins := make([]string, len(binaries))
	copy(bins, binaries)

	callback := func(cur realm) error {
		prms.SetSysParamInt64(nodeModulePrefix, "p", haltHeightKey, height)
		prms.SetSysParamString(nodeModulePrefix, "p", haltMinVersionKey, minVersion)
		prms.SetSysParamString(nodeModulePrefix, "p", haltImageKey, image)
		prms.SetSysParamStrings(nodeModulePrefix, "p", haltBinariesKey, bins)
		chain.Emit("set_halt",
			"height", strconv.FormatInt(height, 10),
			"min_version", minVersion,
			"image", image,
			"binaries", strings.Join(bins, ","),
		)
		return nil
	}

	var desc string
	if height == 0 {
		desc = "Cancel the scheduled chain halt and clear the minimum version and release artifacts."
	} else {
		desc = "Halt the chain at block " + strconv.FormatInt(height, 10) + "." +
			" Requires binary version >= " + minVersion + " to resume."
		if image != "" {
			desc += "\n\nImage: " + image
		}
		if len(bins) > 0 {
			desc += "\n\nBinaries:\n- " + strings.Join(bins, "\n- ")
		}
	}

	e := dao.NewSimpleExecutor(0, cur, callback, "")
	return dao.NewProposalRequest("Set node halt height and release artifacts", desc, e)
}
