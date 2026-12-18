package gnolang

import (
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	"github.com/gnolang/gno/tm2/pkg/store/iavl"
	stypes "github.com/gnolang/gno/tm2/pkg/store/types"
)

// The realm-value and literal-result rules are deploy-gate rules: a new
// deploy is refused, source already on chain (genesis replay) is not.
func TestRealmRulesSkipSourceAlreadyOnChain(t *testing.T) {
	dep := &std.MemPackage{
		Type: MPUserProd, Name: "dep", Path: "gno.land/r/demo/dep",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: "module = \"gno.land/r/demo/dep\"\ngno = \"0.9\"\n"},
			{Name: "a.gno", Body: "package dep\n\ntype Cfg struct{ N int }\n\nvar c = &Cfg{N: 1}\n\nfunc Get() *Cfg { return c }\n"},
		},
	}
	for _, tc := range []struct{ name, body, want string }{
		{"realm value", "import \"gno.land/r/demo/dep\"\n\nfunc N() int { c := *dep.Get(); return c.N }", "outside its realm"},
		{"literal result", "func F(cur realm) { g := func() realm { return cur }; _ = g }", "result cannot hold a realm value: realm"},
		{"literal result by struct", "type h struct{ r map[string]realm }\n\nfunc F() { g := func() *h { return nil }; _ = g }", "result cannot hold a realm value: *h"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := TypeCheckOptions{Getter: mockPackageGetter{dep}, Mode: TCLatestStrict, ProdOnly: true}
			if _, err := TypeCheckMemPackage(probePkg(tc.body), opts); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("new deploy: want %q, got %v", tc.want, err)
			}
			opts.AlreadyOnChain = true
			if _, err := TypeCheckMemPackage(probePkg(tc.body), opts); err != nil {
				t.Fatalf("source already on chain refused: %v", err)
			}
		})
	}
}

// Boot re-preprocesses stored packages; a literal whose result holds realm
// must not stop it (the rule lives in the deploy gate).
func TestBootAcceptsStoredLitRealmResult(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"direct", "func F(cur realm) { g := func() realm { return cur }; _ = g }"},
		{"ptr to struct with realm map", "type holder struct{ r map[string]realm }\n\nfunc F() { g := func() *holder { return nil }; _ = g }"},
		{"func returning func", "type cb func(cur realm) realm\n\ntype reg struct{ f func() cb }\n\nfunc F() { g := func() *reg { return nil }; _ = g }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := memdb.NewMemDB()
			store := NewStore(nil,
				dbadapter.StoreConstructor(db, stypes.StoreOptions{}),
				iavl.StoreConstructor(db, stypes.StoreOptions{}))
			store.AddMemPackage(&std.MemPackage{
				Type: MPUserAll, Name: "stored", Path: "gno.land/r/demo/stored",
				Files: []*std.MemFile{{Name: "a.gno", Body: "package stored\n\n" + tc.body + "\n"}},
			}, MPUserAll)
			m := NewMachineWithOptions(MachineOptions{Store: store})
			defer m.Release()
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("boot preprocess refused stored package: %v", r)
				}
			}()
			m.PreprocessAllFilesAndSaveBlockNodes()
		})
	}
}

// walkCaptures charges the argument's own captures too: the work is per
// capture from the first level, not only below it.
func TestWalkCapturesChargesFirstLevel(t *testing.T) {
	const k = 1000
	cost := func(n int) int64 {
		fv := &FuncValue{}
		for range n {
			fv.Captures = append(fv.Captures, TypedValue{V: &HeapItemValue{}})
		}
		m := &Machine{lends: map[*FuncValue]*lendTag{{}: {}}}
		m.dropCapturedLends(fv)
		return m.Cycles
	}
	if got, want := cost(k)-cost(0), int64(k*OpCPUSlopeCallCapture); got < want {
		t.Fatalf("%d first-level captures charged %d cycles, want >= %d", k, got, want)
	}
}
