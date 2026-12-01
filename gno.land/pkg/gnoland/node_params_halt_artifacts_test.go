package gnoland

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/gnolang/gno/tm2/pkg/sdk"
)

var testDigest = "sha256:" + strings.Repeat("ab", 32)

// The case tables below are also the realm's: TestHaltArtifactCasesMatchRealm
// writes them into examples/gno.land/r/sys/params, where gno test checks that
// NewSetHaltWithArtifactsRequest accepts exactly the values the node accepts.

var haltImageValid = map[string]string{
	"empty clears":            "",
	"release":                 "v1.9.0@" + testDigest,
	"rc":                      "v1.9.0-rc.1@" + testDigest,
	"any hex":                 "v10.0.12@sha256:" + strings.Repeat("0123456789abcdef", 4),
	"longest version":         "v1.9.0-" + strings.Repeat("a", maxHaltVersionLen-len("v1.9.0-")) + "@" + testDigest,
	"pre-release identifiers": "v0.0.0-0.a-b.RC1@" + testDigest,
}

// Each case names the rule that must refuse it.
var haltImageInvalid = map[string]struct{ value, reason string }{
	"no version":            {testDigest, "want vX.Y.Z@sha256:<hex>"},
	"empty version":         {"@" + testDigest, "is not a release tag"},
	"no v prefix":           {"1.9.0@" + testDigest, "is not a release tag"},
	"two components":        {"v1.9@" + testDigest, "is not a release tag"},
	"leading zero":          {"v01.9.0@" + testDigest, "is not a release tag"},
	"pre-release leading 0": {"v1.9.0-rc.01@" + testDigest, "is not a release tag"},
	"empty pre-release":     {"v1.9.0-@" + testDigest, "is not a release tag"},
	"empty pre-release id":  {"v1.9.0-rc..1@" + testDigest, "is not a release tag"},
	"underscore":            {"v1.9.0-rc_1@" + testDigest, "is not a release tag"},
	"build metadata":        {"v1.9.0+abc@" + testDigest, "is not a release tag"},
	"betanet tag":           {"chain/gnoland1.1@" + testDigest, "is not a release tag"},
	"launch tag":            {"chain/mainnet@" + testDigest, "is not a release tag"},
	"version too long":      {"v1.9.0-" + strings.Repeat("a", 58) + "@" + testDigest, "longer than 64 bytes"},
	"no digest":             {"v1.9.0", "want vX.Y.Z@sha256:<hex>"},
	"empty digest":          {"v1.9.0@", "want the sha256 algorithm"},
	"other algorithm":       {"v1.9.0@sha512:" + strings.Repeat("ab", 32), "want the sha256 algorithm"},
	"short hex":             {"v1.9.0@sha256:" + strings.Repeat("ab", 31), "must have 64 hex characters"},
	"long hex":              {"v1.9.0@sha256:" + strings.Repeat("ab", 33), "must have 64 hex characters"},
	"uppercase hex":         {"v1.9.0@sha256:" + strings.Repeat("AB", 32), "must be lowercase hex"},
	"non-hex":               {"v1.9.0@sha256:" + strings.Repeat("zz", 32), "must be lowercase hex"},
	"image ref, no version": {"ghcr.io/gnolang/gno/gnoland:v1.9.0@" + testDigest, "is not a release tag"},
}

var haltBinariesValid = map[string][]string{
	"empty clears": {},
	"nil clears":   nil,
	"one":          {"linux/amd64=v1.9.0@" + testDigest},
	"four": {
		"darwin/amd64=v1.9.0@" + testDigest, "darwin/arm64=v1.9.0@" + testDigest,
		"linux/amd64=v1.9.0@" + testDigest, "linux/arm64=v1.9.0@" + testDigest,
	},
	"rc":      {"linux/amd64=v1.9.0-rc.2@" + testDigest},
	"longest": longestBinaries(),
}

var haltBinariesInvalid = map[string]struct {
	value  []string
	reason string
}{
	"no platform":         {[]string{"v1.9.0@" + testDigest}, "want <os>/<arch>="},
	"empty platform":      {[]string{"=v1.9.0@" + testDigest}, "platform must be <os>/<arch>"},
	"os only":             {[]string{"linux=v1.9.0@" + testDigest}, "platform must be <os>/<arch>"},
	"empty arch":          {[]string{"linux/=v1.9.0@" + testDigest}, "platform must be <os>/<arch>"},
	"three parts":         {[]string{"linux/arm/v7=v1.9.0@" + testDigest}, "platform must be <os>/<arch>"},
	"uppercase platform":  {[]string{"Linux/amd64=v1.9.0@" + testDigest}, "platform must be <os>/<arch>"},
	"long platform part":  {[]string{strings.Repeat("a", 17) + "/amd64=v1.9.0@" + testDigest}, "platform must be <os>/<arch>"},
	"long platform":       {[]string{strings.Repeat("a", 40) + "=v1.9.0@" + testDigest}, "platform longer than 33 bytes"},
	"bad artifact":        {[]string{"linux/amd64=v1.9.0"}, "want vX.Y.Z@sha256:<hex>"},
	"empty artifact":      {[]string{"linux/amd64="}, "want vX.Y.Z@sha256:<hex>"},
	"duplicate platform":  {[]string{"linux/amd64=v1.9.0@" + testDigest, "linux/amd64=v1.9.0@" + testDigest}, "listed twice"},
	"mixed versions":      {[]string{"linux/amd64=v1.9.0@" + testDigest, "linux/arm64=v1.9.1@" + testDigest}, "differs from"},
	"too many entries":    {tooManyBinaries(), "17 entries, at most 16"},
	"betanet tag version": {[]string{"linux/amd64=chain/gnoland1.1@" + testDigest}, "is not a release tag"},
}

func TestWillSetParamHaltImage(t *testing.T) {
	t.Parallel()

	npk := nodeParamsKeeper{}

	for name, v := range haltImageValid {
		t.Run("valid/"+name, func(t *testing.T) {
			t.Parallel()
			assert.NotPanics(t, func() { npk.WillSetParam(sdk.Context{}, "p:halt_image", v) })
		})
	}

	for name, tc := range haltImageInvalid {
		t.Run("invalid/"+name, func(t *testing.T) {
			t.Parallel()
			assertPanicContains(t, "invalid halt_image", tc.reason,
				func() { npk.WillSetParam(sdk.Context{}, "p:halt_image", tc.value) })
		})
	}

	t.Run("wrong type", func(t *testing.T) {
		t.Parallel()
		assert.PanicsWithValue(t, "halt_image must be a string, got []string",
			func() { npk.WillSetParam(sdk.Context{}, "p:halt_image", []string{"v1.9.0@" + testDigest}) })
	})
}

func TestWillSetParamHaltBinaries(t *testing.T) {
	t.Parallel()

	npk := nodeParamsKeeper{}

	for name, v := range haltBinariesValid {
		t.Run("valid/"+name, func(t *testing.T) {
			t.Parallel()
			assert.NotPanics(t, func() { npk.WillSetParam(sdk.Context{}, "p:halt_binaries", v) })
		})
	}

	for name, tc := range haltBinariesInvalid {
		t.Run("invalid/"+name, func(t *testing.T) {
			t.Parallel()
			assertPanicContains(t, "invalid halt_binaries", tc.reason,
				func() { npk.WillSetParam(sdk.Context{}, "p:halt_binaries", tc.value) })
		})
	}

	t.Run("wrong type", func(t *testing.T) {
		t.Parallel()
		assert.PanicsWithValue(t, "halt_binaries must be []string, got string",
			func() { npk.WillSetParam(sdk.Context{}, "p:halt_binaries", "linux/amd64=v1.9.0@"+testDigest) })
	})
}

// The artifact keys are data: writing them must not ask for the flush point
// that halt_height and halt_min_version need.
func TestWillSetParamHaltArtifactsNoFlushPoint(t *testing.T) {
	t.Parallel()

	flushes := 0
	npk := nodeParamsKeeper{requireFlushPoint: func() { flushes++ }}
	ctx := sdk.Context{}.WithMode(sdk.RunTxModeDeliver)

	npk.WillSetParam(ctx, "p:halt_image", "v1.9.0@"+testDigest)
	npk.WillSetParam(ctx, "p:halt_binaries", []string{"linux/amd64=v1.9.0@" + testDigest})
	assert.Zero(t, flushes)

	npk.WillSetParam(ctx, "p:halt_min_version", "v1.9.0")
	assert.Equal(t, 1, flushes, "control: a halt param asks for a flush point")
}

// longestBinaries is the longest halt_binaries the node accepts: 16 entries
// at the longest platform and version.
func longestBinaries() []string {
	v := "v1.9.0-" + strings.Repeat("a", maxHaltVersionLen-len("v1.9.0-"))
	list := make([]string, maxHaltBinaries)
	for i := range list {
		list[i] = fmt.Sprintf("%s%02d/%s=%s@%s", strings.Repeat("a", 14), i, strings.Repeat("b", 16), v, testDigest)
	}
	return list
}

// tooManyBinaries is one entry more than the node accepts.
func tooManyBinaries() []string {
	list := make([]string, maxHaltBinaries+1)
	for i := range list {
		list[i] = fmt.Sprintf("linux/arch%d=v1.9.0@%s", i, testDigest)
	}
	return list
}

// The set_halt event NewSetHaltWithArtifactsRequest emits joins the list in
// one attribute, which chain.Emit caps at 4096 bytes.
func TestHaltBinariesFitAnEventAttribute(t *testing.T) {
	t.Parallel()

	list := longestBinaries()
	assert.NoError(t, validateHaltBinaries(list))
	assert.LessOrEqual(t, len(strings.Join(list, ",")), 4096)
}

func assertPanicContains(t *testing.T, prefix, reason string, f func()) {
	t.Helper()

	defer func() {
		t.Helper()
		r := recover()
		if !assert.NotNil(t, r, "want a panic") {
			return
		}
		msg := fmt.Sprint(r)
		assert.True(t, strings.HasPrefix(msg, prefix), "panic %q, want prefix %q", msg, prefix)
		assert.Contains(t, msg, reason)
	}()
	f()
}
