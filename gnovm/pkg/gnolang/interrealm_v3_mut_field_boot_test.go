package gnolang

import (
	"fmt"
	"io"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
)

// r3f1Run runs f on a machine over st and returns what it panicked with, or "".
func r3f1Run(st Store, f func(m *Machine)) (err string) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Sprint(r)
		}
	}()
	m := NewMachineWithOptions(MachineOptions{Store: st, Output: io.Discard})
	defer m.Release()
	f(m)
	return ""
}

// A /p/ type with a mut mark inside it and a realm relying on it: what one
// store accepts, a fresh store over the same database (a restart) must accept.
func TestInterrealmV3MutFieldShapesBootAgree(t *testing.T) {
	const box = "package ifc\ntype Box struct{ V int }\n"
	const imp = "package dep\nimport \"gno.land/p/demo/ifc\"\n"
	cases := []struct {
		name, lib, dep string
		ctl            bool // control: no mark lost, deploy and boot must both accept
	}{
		{"iface_result", box + "type Getter interface{ Get() mut *Box }\n", imp + "func use(g mut ifc.Getter) int { p := g.Get(); p.V = 3; return p.V }\n", false},
		{"struct_field", box + "type Holder struct{ B mut *Box }\n", imp + "func use(h mut *ifc.Holder) { h.B.V = 4 }\n", false},
		{"func_type", box + "type Fn func() mut *Box\n", imp + "func use(f ifc.Fn) { f().V = 5 }\n", false},
		{"slice_elem", box + "type L []mut *Box\n", imp + "func use(l mut ifc.L) { l[0].V = 6 }\n", false},
		{"mut_iface_decl", "package ifc\ntype S interface{ Set(int) }\ntype MS mut S\n", imp + "func use(s ifc.MS) mut ifc.S { return s }\n", false},
		{"scoped_func_type", "package ifc\ntype Cb scoped func()\nfunc Run(cb Cb) { cb() }\n", imp + "var x int\nfunc use(cur realm) { ifc.Run(func() { x = 1 }) }\n", false},
		{"type_alias_mut", box + "type MP = mut *Box\n", imp + "func use(p ifc.MP) { p.V = 7 }\n", false},
		{"multi_method_iface", box + "type API interface{ Z() int; A() mut *Box }\n", imp + "func use(a mut ifc.API) { a.A().V = 8 }\n", false},
		{"control_no_mark", box + "type Holder struct{ B *Box }\n", imp + "func use(h mut *ifc.Holder) { h.B = &ifc.Box{V: 4} }\n", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []string{"same", "split", "restart"} {
				db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
				st := NewStore(nil, db, db)
				deploy := func(target Store, path, name, body string) string {
					mp := &std.MemPackage{Type: MPUserProd, Name: name, Path: path, Files: []*std.MemFile{
						{Name: "gnomod.toml", Body: GenGnoModV3(path)}, {Name: name + ".gno", Body: body}}}
					return r3f1Run(target, func(m *Machine) { m.RunMemPackage(mp, true) })
				}
				if err := deploy(st, "gno.land/p/demo/ifc", "ifc", tc.lib); err != "" {
					t.Fatalf("mode=%s: lib refused: %s", mode, err)
				}
				depStore := Store(st)
				switch mode {
				case "split":
					depStore = st.BeginTransaction(nil, nil, nil, nil)
				case "restart":
					// A restarted node: the lib comes back from the database.
					fresh := NewStore(nil, db, db)
					if err := r3f1Run(fresh, func(m *Machine) { m.PreprocessAllFilesAndSaveBlockNodes() }); err != "" {
						t.Fatalf("mode=%s: restart panics: %s", mode, err)
					}
					depStore = fresh.BeginTransaction(nil, nil, nil, nil)
				}
				if err := deploy(depStore, "gno.land/r/demo/dep", "dep", tc.dep); err != "" {
					t.Fatalf("mode=%s: dep refused at deploy: %s", mode, err)
				}
				if tx, ok := depStore.(TransactionStore); ok {
					tx.Write()
				}
				boot := r3f1Run(NewStore(nil, db, db), func(m *Machine) { m.PreprocessAllFilesAndSaveBlockNodes() })
				if boot != "" {
					t.Fatalf("mode=%s: deploy accepted the realm, but the restarted node panics: %s", mode, boot)
				}
			}
		})
	}
}
