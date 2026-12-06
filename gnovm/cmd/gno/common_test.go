package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFileExistsDirExists(t *testing.T) {
	tmp := t.TempDir()
	file := filepath.Join(tmp, "file.gno")
	require.NoError(t, os.WriteFile(file, nil, 0o644))
	dir := filepath.Join(tmp, "dir")
	require.NoError(t, os.Mkdir(dir, 0o755))

	tcs := []struct {
		name       string
		path       string
		fileExists bool
		dirExists  bool
	}{
		{"regular file", file, true, false},
		{"directory", dir, false, true},
		{"missing", filepath.Join(tmp, "missing"), false, false},
		// os.Stat fails with an error other than "not exist":
		// ENOTDIR on unix.
		{"path under a regular file", filepath.Join(file, "child"), false, false},
		// ERROR_INVALID_NAME on Windows, e.g. a type-check error location.
		{"location suffix", file + ":12:3", false, false},
		{"invalid name", filepath.Join(tmp, "a<b>"), false, false},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.fileExists, fileExists(tc.path), "fileExists")
			assert.Equal(t, tc.dirExists, dirExists(tc.path), "dirExists")
		})
	}
}
