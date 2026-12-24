package main

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var update = flag.Bool("update-golden-tests", false, "update golden test files")

func TestIntegration(t *testing.T) {
	chdir(t, "testdata/integration")
	skipExternalTools = true

	err := _main(".")
	t.Cleanup(func() { os.Remove("generated.go") })
	require.NoError(t, err)

	got, err := os.ReadFile("generated.go")
	require.NoError(t, err)

	want, err := os.ReadFile("generated.go.golden")
	require.NoError(t, err)

	if *update {
		require.NoError(t, os.WriteFile("generated.go.golden", got, 0o644))
	} else {
		assert.Equal(t, string(want), string(got))
	}
}

func TestWalkStdlibsGnoVersionGate(t *testing.T) {
	root := t.TempDir()

	// Legacy gno 0.9 package: `mut` is an ordinary parameter identifier and must NOT be stripped.
	legacyDir := filepath.Join(root, "legacy")
	require.NoError(t, os.MkdirAll(legacyDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(legacyDir, "gnomod.toml"), []byte("module = \"legacy\"\ngno = \"0.9\"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(legacyDir, "legacy.gno"), []byte("package legacy\n\nfunc TakeMutName(a int, mut string) string\n"), 0o644))

	// Gno 0.10 package: `mut` and `scoped` type qualifiers must be stripped for go/parser.
	v10Dir := filepath.Join(root, "v10")
	require.NoError(t, os.MkdirAll(v10Dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(v10Dir, "gnomod.toml"), []byte("module = \"v10\"\ngno = \"0.10\"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(v10Dir, "v10.gno"), []byte("package v10\n\nfunc Write(p mut []byte, cb scoped func(int)) int\n"), 0o644))

	pkgs, err := walkStdlibs(root)
	require.NoError(t, err)
	require.Len(t, pkgs, 2)

	byPath := map[string]*pkgData{}
	for _, p := range pkgs {
		byPath[p.importPath] = p
	}
	require.Contains(t, byPath, "legacy")
	assert.False(t, byPath["legacy"].isV3)
	require.Len(t, byPath["legacy"].gnoBodyless, 1)
	assert.Equal(t, "TakeMutName", byPath["legacy"].gnoBodyless[0].Name.Name)

	require.Contains(t, byPath, "v10")
	assert.True(t, byPath["v10"].isV3)
	require.Len(t, byPath["v10"].gnoBodyless, 1)
	assert.Equal(t, "Write", byPath["v10"].gnoBodyless[0].Name.Name)
}
