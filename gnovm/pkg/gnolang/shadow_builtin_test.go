package gnolang

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	"github.com/gnolang/gno/tm2/pkg/store/iavl"
	stypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

// newBuiltin stands for a builtin added after the shadowing rule was relaxed:
// in the uverse, not in protectedUverseNames.
const newBuiltin Name = "newbuiltin"

// Defined in init, before any test runs, so no test reads the uverse while it
// changes; the uverse package value is rebuilt from its node, as
// makeUverseNode does, so the new builtin has a value too.
func init() {
	UverseNode().Define2(true, newBuiltin, gTypeType, asValue(IntType), NameSource{})
	uverseValue = uverseNode.NewPackage(nil)
}

// runShadowTest runs the files of package gno.land/p/test/shadow, after saving
// a package gno.land/p/test/dep for them to import, and returns what it
// printed.
func runShadowTest(t *testing.T, body string) string {
	t.Helper()
	db := memdb.NewMemDB()
	store := NewStore(nil, dbadapter.StoreConstructor(db, stypes.StoreOptions{}), iavl.StoreConstructor(db, stypes.StoreOptions{}))
	var buf bytes.Buffer
	m := NewMachineWithOptions(MachineOptions{Output: &buf, Store: store})
	defer m.Release()
	m.RunMemPackage(&std.MemPackage{
		Type:  MPUserProd,
		Name:  "dep",
		Path:  "gno.land/p/test/dep",
		Files: []*std.MemFile{{Name: "dep.gno", Body: "package dep\n\nfunc Hello() string { return \"hello\" }\n"}},
	}, true)
	m2 := NewMachineWithOptions(MachineOptions{Output: &buf, Store: store})
	defer m2.Release()
	m2.RunMemPackage(&std.MemPackage{
		Type:  MPUserProd,
		Name:  "shadow",
		Path:  "gno.land/p/test/shadow",
		Files: []*std.MemFile{{Name: "shadow.gno", Body: body}},
	}, false)
	m2.RunMain()
	return buf.String()
}

// TestShadowNewBuiltin pins that a builtin added after the shadowing rule was
// relaxed can be shadowed by every kind of declaration, as a package already
// using its name must keep compiling once it exists, while the builtins that
// existed before cannot.
func TestShadowNewBuiltin(t *testing.T) {
	t.Run("import alias", func(t *testing.T) {
		require.Equal(t, "hello\n", runShadowTest(t, `package shadow

import newbuiltin "gno.land/p/test/dep"

func main() { println(newbuiltin.Hello()) }
`))
	})
	t.Run("package-level declaration", func(t *testing.T) {
		require.Equal(t, "shadowed\n", runShadowTest(t, `package shadow

var newbuiltin = "shadowed"

func main() { println(newbuiltin) }
`))
	})
	t.Run("local definition and parameter", func(t *testing.T) {
		require.Equal(t, "3\n4\n", runShadowTest(t, `package shadow

func f(newbuiltin int) int { return newbuiltin + 1 }

func main() {
	newbuiltin := 3
	println(newbuiltin)
	println(f(newbuiltin))
}
`))
	})
	t.Run("still usable where not shadowed", func(t *testing.T) {
		require.Equal(t, "7\n", runShadowTest(t, `package shadow

func main() {
	var x newbuiltin = 7
	println(x)
}
`))
	})
	t.Run("protected builtins stay protected", func(t *testing.T) {
		defer func() {
			require.Contains(t, fmt.Sprint(recover()), "builtin identifiers cannot be shadowed: len")
		}()
		runShadowTest(t, `package shadow

var len = 1

func main() {}
`)
		t.Fatal("shadowing len did not panic")
	})
}

// TestShadowNewBuiltinUseBeforeDecl pins that a package's own declaration of
// a new builtin's name wins over the builtin wherever it is used in the
// package, including before the declaration, as package scope has no order.
func TestShadowNewBuiltinUseBeforeDecl(t *testing.T) {
	const structT = "struct{( string),( string)}"
	for _, tc := range []struct{ name, decls, main, want string }{
		{
			"var",
			"var limit = newbuiltin\nvar newbuiltin = 10",
			"println(limit)",
			"10\n",
		},
		{
			"const",
			"const c = newbuiltin * 2\nconst newbuiltin = 5",
			"println(c)",
			"10\n",
		},
		{
			"type",
			"type T newbuiltin\ntype newbuiltin struct{ A, B string }",
			"var v T; println(v)",
			"(" + structT + " gno.land/p/test/shadow.T)\n",
		},
		{
			"struct field",
			"type S struct{ F newbuiltin }\ntype newbuiltin struct{ A, B string }",
			"var v S; println(v.F)",
			"(" + structT + " gno.land/p/test/shadow.newbuiltin)\n",
		},
		{
			"array type",
			"type A [2]newbuiltin\ntype newbuiltin struct{ A, B string }",
			"var a A; println(a[0])",
			"(" + structT + " gno.land/p/test/shadow.newbuiltin)\n",
		},
		{
			"method",
			"func (n newbuiltin) M() string { return n.A }\ntype newbuiltin struct{ A, B string }",
			`println(newbuiltin{A: "a"}.M())`,
			"a\n",
		},
		{
			// A local scope starts at its declaration, so x is the builtin.
			"local use then define",
			"",
			"var x newbuiltin = 2; newbuiltin := 3; println(x, newbuiltin)",
			"2 3\n",
		},
		{
			"local use of package declaration then define",
			"var newbuiltin = 10",
			"x := newbuiltin; newbuiltin := 3; println(x, newbuiltin)",
			"10 3\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "package shadow\n\n" + tc.decls + "\n\nfunc main() { " + tc.main + " }\n"
			require.Equal(t, tc.want, runShadowTest(t, body))
		})
	}
}

// TestProtectedUverseNames pins the protected names as exactly the builtins
// that existed when the rule was relaxed, so that neither a removal from the
// list nor a new builtin missing from the test goes unnoticed. Names starting
// with a dot are internal: no source can spell them.
func TestProtectedUverseNames(t *testing.T) {
	var got []Name
	for _, n := range UverseNode().GetBlockNames() {
		if n != newBuiltin && !strings.HasPrefix(string(n), ".") {
			got = append(got, n)
		}
	}
	want := slices.Collect(maps.Keys(protectedUverseNames))
	require.ElementsMatch(t, want, got)
}
