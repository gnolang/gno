package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A path under a regular file makes os.Stat return ENOTDIR and a nil
// FileInfo on unix. fileExists and dirExists must report false instead
// of dereferencing that nil FileInfo.
func TestFileExistsDirExists(t *testing.T) {
	tmp := t.TempDir()
	file := filepath.Join(tmp, "file.gno")
	require.NoError(t, os.WriteFile(file, nil, 0o644))

	path := filepath.Join(file, "child")
	assert.False(t, fileExists(path))
	assert.False(t, dirExists(path))
}
