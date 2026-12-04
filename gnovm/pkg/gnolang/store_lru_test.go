package gnolang

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// lruFile stores one file node for path, importing imports.
func lruFile(l *lruNodes, path string, imports ...string) {
	fn := &FileNode{}
	for _, imp := range imports {
		fn.Decls = append(fn.Decls, &ImportDecl{PkgPath: imp})
	}
	l.Set(Location{PkgPath: path, File: "f.gno"}, fn)
}

func lruKept(l *lruNodes) []string {
	var out []string
	for path := range l.pkgs {
		out = append(out, path)
	}
	slices.Sort(out)
	return out
}

func TestLRUNodesTrim(t *testing.T) {
	noSource := map[string]bool{"gno.land/e/x/run": true}
	hasSource := func(path string) bool { return !noSource[path] }
	const a, b, c, d, e = "gno.land/p/a", "gno.land/r/b", "gno.land/r/c", "gno.land/r/d", "gno.land/e/x/run"
	touch := func(l *lruNodes, path string) { l.Get(Location{PkgPath: path, File: "f.gno"}) }

	t.Run("coldest first, importer goes before what it imports", func(t *testing.T) {
		l := newLRUNodes(1)
		lruFile(l, "strings")
		lruFile(l, a, "strings")
		lruFile(l, b, a)
		lruFile(l, c)
		touch(l, c)
		touch(l, a) // b is coldest, then c
		require.Equal(t, 2, l.trim(hasSource))
		require.Equal(t, []string{a, "strings"}, lruKept(l))
	})
	t.Run("a cold package stays while a hot importer does", func(t *testing.T) {
		l := newLRUNodes(2)
		lruFile(l, a)
		lruFile(l, c)
		lruFile(l, b, a)
		lruFile(l, d)
		touch(l, b) // a is coldest by its own use but hot through b
		require.Equal(t, 2, l.trim(hasSource))
		require.Equal(t, []string{a, b}, lruKept(l))
	})
	t.Run("an importer that cannot be rebuilt pins what it imports", func(t *testing.T) {
		l := newLRUNodes(1)
		lruFile(l, a)
		lruFile(l, b)
		lruFile(l, e, a, b)
		require.Equal(t, 0, l.trim(hasSource), "e is not counted; a and b are pinned by e")
		require.Equal(t, []string{e, a, b}, lruKept(l))
	})
	t.Run("under budget is a no-op", func(t *testing.T) {
		l := newLRUNodes(3)
		lruFile(l, a)
		lruFile(l, b, a)
		require.Equal(t, 0, l.trim(hasSource))
		_, ok := l.Get(Location{PkgPath: a, File: "f.gno"})
		require.True(t, ok)
	})
}
