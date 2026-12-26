package gnolang

import (
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	"github.com/gnolang/gno/tm2/pkg/store/iavl"
	stypes "github.com/gnolang/gno/tm2/pkg/store/types"
)

// A comparison takes a named bool type where it is assigned to one, but not as
// an operand of && or ||. There it would change the type of the whole expression, and
// preprocess would refuse these, which a deployed package may contain. A node
// preprocesses every stored package when it starts, so it would not boot.
func TestBootPreprocessesStoredNamedBoolOperands(t *testing.T) {
	for _, body := range []string{
		"return bool(n == 1 && f || n == 1 && m == 2)",
		"return bool((n == 1 && f) && (n == 1 && m == 2))",
		"return (n == 1 && f) == (n == 1 && m == 2)",
		"return (n == 1 || f) == (n == 1 || m == 2)",
		"ok := n == 1 && f; return bool(ok || (n == 1 && m == 2))",
		"ok := n == 1 && f; return bool(ok && !(n == 1 && m == 3))",
		"ok := n == 1 && f; ok = n == 1 && m == 2; return bool(ok)",
		"ok := n == 1 && f; for i := 0; i < 1; i++ { ok = n == 1 || m == 3 }; return bool(ok)",
		"return bool(f && n == 1)",
		"switch f { case n == 1: return true }; return false",
		"switch n == 1 { case f == (m == 2): return true }; return false",
		"return f == (n == 1) || n == 1 && m == 2",
	} {
		t.Run(body, func(t *testing.T) {
			db := memdb.NewMemDB()
			store := NewStore(nil,
				dbadapter.StoreConstructor(db, stypes.StoreOptions{}),
				iavl.StoreConstructor(db, stypes.StoreOptions{}))
			store.AddMemPackage(&std.MemPackage{
				Type: MPUserAll, Name: "stored", Path: "gno.land/p/demo/stored",
				Files: []*std.MemFile{{
					Name: "a.gno",
					Body: "package stored\n\ntype Flag bool\n\nfunc F(n, m int, f Flag) bool { " + body + " }\n",
				}},
			}, MPUserAll)

			m := NewMachineWithOptions(MachineOptions{Store: store})
			defer m.Release()
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("a restarting node failed to boot on a stored package: %v", r)
				}
			}()
			m.PreprocessAllFilesAndSaveBlockNodes()
		})
	}
}
