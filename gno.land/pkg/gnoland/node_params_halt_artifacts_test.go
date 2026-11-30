package gnoland

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/gnolang/gno/tm2/pkg/sdk"
)

var testDigest = "sha256:" + strings.Repeat("ab", 32)

func TestWillSetParamHaltImage(t *testing.T) {
	t.Parallel()

	npk := nodeParamsKeeper{}

	valid := []string{
		"",
		"v1.9.0@" + testDigest,
		"v1.9.0-rc.1@" + testDigest,
		"v10.0.12@sha256:" + strings.Repeat("0123456789abcdef", 4),
	}
	for _, v := range valid {
		t.Run("valid/"+v, func(t *testing.T) {
			t.Parallel()
			assert.NotPanics(t, func() { npk.WillSetParam(sdk.Context{}, "p:halt_image", v) })
		})
	}

	invalid := map[string]string{
		"no version":            testDigest,
		"empty version":         "@" + testDigest,
		"no v prefix":           "1.9.0@" + testDigest,
		"two components":        "v1.9@" + testDigest,
		"build metadata":        "v1.9.0+abc@" + testDigest,
		"betanet tag":           "chain/gnoland1.1@" + testDigest,
		"launch tag":            "chain/mainnet@" + testDigest,
		"no digest":             "v1.9.0",
		"empty digest":          "v1.9.0@",
		"other algorithm":       "v1.9.0@sha512:" + strings.Repeat("ab", 32),
		"short hex":             "v1.9.0@sha256:" + strings.Repeat("ab", 31),
		"long hex":              "v1.9.0@sha256:" + strings.Repeat("ab", 33),
		"uppercase hex":         "v1.9.0@sha256:" + strings.Repeat("AB", 32),
		"non-hex":               "v1.9.0@sha256:" + strings.Repeat("zz", 32),
		"image ref, no version": "ghcr.io/gnolang/gno/gnoland:v1.9.0@" + testDigest,
	}
	for name, v := range invalid {
		t.Run("invalid/"+name, func(t *testing.T) {
			t.Parallel()
			assert.PanicsWithValue(t, fmt.Sprintf("invalid halt_image %q: %v", v, mustErr(parseHaltArtifact(v))),
				func() { npk.WillSetParam(sdk.Context{}, "p:halt_image", v) })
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
	ref := "v1.9.0@" + testDigest

	valid := map[string][]string{
		"empty clears": {},
		"nil clears":   nil,
		"one":          {"linux/amd64=" + ref},
		"four": {
			"darwin/amd64=" + ref, "darwin/arm64=" + ref,
			"linux/amd64=" + ref, "linux/arm64=" + ref,
		},
		"rc": {"linux/amd64=v1.9.0-rc.2@" + testDigest},
	}
	for name, v := range valid {
		t.Run("valid/"+name, func(t *testing.T) {
			t.Parallel()
			assert.NotPanics(t, func() { npk.WillSetParam(sdk.Context{}, "p:halt_binaries", v) })
		})
	}

	tooMany := make([]string, maxHaltBinaries+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("linux/arch%d=%s", i, ref)
	}
	invalid := map[string][]string{
		"no platform":         {ref},
		"empty platform":      {"=" + ref},
		"os only":             {"linux=" + ref},
		"empty arch":          {"linux/=" + ref},
		"three parts":         {"linux/arm/v7=" + ref},
		"uppercase platform":  {"Linux/amd64=" + ref},
		"bad artifact":        {"linux/amd64=v1.9.0"},
		"empty artifact":      {"linux/amd64="},
		"duplicate platform":  {"linux/amd64=" + ref, "linux/amd64=" + ref},
		"mixed versions":      {"linux/amd64=" + ref, "linux/arm64=v1.9.1@" + testDigest},
		"too many entries":    tooMany,
		"betanet tag version": {"linux/amd64=chain/gnoland1.1@" + testDigest},
	}
	for name, v := range invalid {
		t.Run("invalid/"+name, func(t *testing.T) {
			t.Parallel()
			assert.PanicsWithValue(t, fmt.Sprintf("invalid halt_binaries: %v", validateHaltBinaries(v)),
				func() { npk.WillSetParam(sdk.Context{}, "p:halt_binaries", v) })
		})
	}

	t.Run("wrong type", func(t *testing.T) {
		t.Parallel()
		assert.PanicsWithValue(t, "halt_binaries must be []string, got string",
			func() { npk.WillSetParam(sdk.Context{}, "p:halt_binaries", "linux/amd64="+ref) })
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

func mustErr(_ string, err error) error {
	if err == nil {
		panic("expected an error")
	}
	return err
}
