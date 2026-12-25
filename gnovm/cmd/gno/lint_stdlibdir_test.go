package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsStdlibDir(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	root := filepath.Join(base, "root")
	stdlibs := filepath.Join(root, "gnovm", "stdlibs")
	testStdlibs := filepath.Join(root, "gnovm", "tests", "stdlibs")
	user := filepath.Join(base, "user")
	for _, dir := range []string{
		filepath.Join(stdlibs, "math", "bits"),
		filepath.Join(testStdlibs, "fmt"),
		filepath.Join(root, "gnovm", "stdlibs2"),
		user,
	} {
		require.NoError(t, os.MkdirAll(dir, 0o755))
	}
	rootLink := filepath.Join(base, "link")
	require.NoError(t, os.Symlink(root, rootLink))
	require.NoError(t, os.Symlink(user, filepath.Join(stdlibs, "out")))
	require.NoError(t, os.Symlink(filepath.Join(stdlibs, "math"), filepath.Join(user, "in")))

	for _, tc := range []struct {
		name      string
		root, dir string
		want      bool
	}{
		{"stdlib", root, filepath.Join(stdlibs, "math", "bits"), true},
		{"stdlibs root", root, stdlibs, true},
		{"test stdlib", root, filepath.Join(testStdlibs, "fmt"), true},
		{"sibling sharing the prefix", root, filepath.Join(root, "gnovm", "stdlibs2"), false},
		{"user package", root, user, false},
		{"dir through a link", root, filepath.Join(rootLink, "gnovm", "stdlibs", "math", "bits"), true},
		{"root through a link", rootLink, filepath.Join(stdlibs, "math", "bits"), true},
		{"link into the stdlibs", root, filepath.Join(user, "in", "bits"), true},
		{"link out of the stdlibs", root, filepath.Join(stdlibs, "out"), false},
		{"missing dir", root, filepath.Join(stdlibs, "missing"), false},
		{"missing root", filepath.Join(base, "missing"), filepath.Join(stdlibs, "math"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, isStdlibDir(tc.root, tc.dir))
		})
	}
}
