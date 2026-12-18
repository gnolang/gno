package gnolang

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
)

// cwDeploy deploys p on st and returns what it panicked with, or "".
func cwDeploy(st Store, p icbPkg) string {
	name := p.path[strings.LastIndex(p.path, "/")+1:]
	mod := GenGnoModV3(p.path)
	if p.ver == "0.9" {
		mod = GenGnoModLatest(p.path)
	}
	mpt := MPUserProd
	if IsStdlib(p.path) {
		mpt = MPStdlibProd
	}
	mp := &std.MemPackage{Type: mpt, Name: name, Path: p.path, Files: []*std.MemFile{
		{Name: "gnomod.toml", Body: mod}, {Name: name + ".gno", Body: "package " + name + "\n" + p.body},
	}}
	return r3f1Run(st, func(m *Machine) { m.RunMemPackage(mp, true) })
}

// cwCall calls fn(cur) of path on st and returns its result or "PANIC: ...".
func cwCall(st Store, path, fn string) (res string) {
	defer func() {
		if r := recover(); r != nil {
			res = "PANIC: " + firstLine(fmt.Sprint(r))
		}
	}()
	m := NewMachineWithOptions(MachineOptions{PkgPath: path, Store: st, Output: io.Discard})
	defer m.Release()
	tvs := m.Eval(Call(X(fn), Nx(".origin")))
	return tvs[0].String()
}

// A check of who owns a value gives the same answer whether the value is in
// the node's cache (warm) or loaded from the database (cold, after a restart).
func TestV3OwnerCheckWarmColdAgree(t *testing.T) {
	pkgs := []icbPkg{
		{"gno.land/p/demo/cwlib", "0.10", `
func Check(x mut any) bool { _, ok := x.(mut []int); return ok }
func Poke(x mut any) int { s := x.(mut []int); s[0] = 9; return s[0] }
`},
		{"gno.land/p/demo/cwold", "0.9", `
func Cp(s []int) { copy(s, []int{6}) }
`},
		{"gno.land/r/demo/cwvic", "0.10", `
import "gno.land/p/demo/cwold"
var S = []int{1, 2}
func Get() []int { return S }
func view() int { cwold.Cp(S); return S[0] }
func CopyRO(cur realm) int { return view() }
func Read(cur realm) int { return S[0] }
`},
		{"gno.land/r/demo/cwcaller", "0.9", `
import ("gno.land/p/demo/cwlib"; "gno.land/r/demo/cwvic")
func Check(cur realm) bool { return cwlib.Check(cwvic.Get()) }
func Poke(cur realm) int { return cwlib.Poke(cwvic.Get()) }
`},
	}
	db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	warm := NewStore(nil, db, db)
	for _, p := range pkgs {
		if e := cwDeploy(warm, p); e != "" {
			t.Fatalf("deploy %s: %s", p.path, firstLine(e))
		}
	}
	cold := func() Store {
		st := NewStore(nil, db, db)
		m := NewMachineWithOptions(MachineOptions{Store: st, Output: io.Discard})
		m.PreprocessAllFilesAndSaveBlockNodes()
		m.Release()
		return st
	}
	const (
		vic    = "gno.land/r/demo/cwvic"
		caller = "gno.land/r/demo/cwcaller"
	)
	cases := []struct{ path, fn, want string }{
		{caller, "Check", "(false bool)"},
		{caller, "Poke", "PANIC: interrealm v3: cannot assert mut []int: object is owned by another realm"},
		{vic, "CopyRO", "PANIC: cannot copy to readonly tainted slice"},
	}
	for _, c := range cases {
		w := cwCall(warm, c.path, c.fn)
		st := cold()
		k := cwCall(st, c.path, c.fn)
		if w != c.want || k != c.want {
			t.Errorf("%s: warm %q, cold %q, want %q", c.fn, w, k, c.want)
		}
		if r := cwCall(st, vic, "Read"); r != "(1 int)" {
			t.Errorf("%s: stored S[0] after cold call = %s, want (1 int)", c.fn, r)
		}
	}
}

// A `mut` alias declared before the type's methods must see them: a crossing
// method called through another realm's alias is refused at deploy, as the
// node does when it re-reads the stored package at start.
func TestV3MutAliasMethodsWarmColdAgree(t *testing.T) {
	db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	warm := NewStore(nil, db, db)
	for _, p := range []icbPkg{
		{"gno.land/r/demo/cwma", "0.10", `
type MySlice []int
type MutSlice = mut MySlice
func (s MySlice) Cross(cur realm) string { return cur.PkgPath() }
func (s MySlice) Len() int { return len(s) }
var S = MySlice{1, 2}
`},
		{"gno.land/r/demo/cwmok", "0.10", `
import "gno.land/r/demo/cwma"
func Len(cur realm) int { return cwma.MutSlice.Len(cwma.S) }
`},
	} {
		if e := cwDeploy(warm, p); e != "" {
			t.Fatalf("deploy %s: %s", p.path, firstLine(e))
		}
	}
	bad := icbPkg{"gno.land/r/demo/cwmbad", "0.10", `
import "gno.land/r/demo/cwma"
func Call(cur realm) string { s := make(cwma.MySlice, 0); return cwma.MutSlice.Cross(s, cur) }
`}
	const want = "cannot cur-call to external realm function"
	if e := cwDeploy(warm, bad); !strings.Contains(e, want) {
		t.Fatalf("warm deploy: got %q, want %q", firstLine(e), want)
	}
	cold := NewStore(nil, db, db)
	m := NewMachineWithOptions(MachineOptions{Store: cold, Output: io.Discard})
	m.PreprocessAllFilesAndSaveBlockNodes()
	m.Release()
	if e := cwDeploy(cold, bad); !strings.Contains(e, want) {
		t.Fatalf("cold deploy: got %q, want %q", firstLine(e), want)
	}
	if r := cwCall(cold, "gno.land/r/demo/cwmok", "Len"); r != "(2 int)" {
		t.Fatalf("cold Len = %s", r)
	}
}

// A mut alias of a type that refers back to it is accepted, and a restarted
// node rebuilds it the same way.
func TestV3RecursiveMutAliasWarmCold(t *testing.T) {
	db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	warm := NewStore(nil, db, db)
	for _, p := range []icbPkg{
		{"gno.land/p/demo/cwra", "0.10", `
type L []M
type M = mut L
type I interface{ Next() N }
type N = mut I
func Len() int { var m M; m = append(m, nil); var n N; if n == nil { return len(m) }; return 0 }
`},
		{"gno.land/r/demo/cwrb", "0.10", `
import "gno.land/p/demo/cwra"
func Len(cur realm) int { return cwra.Len() }
`},
	} {
		if e := cwDeploy(warm, p); e != "" {
			t.Fatalf("deploy %s: %s", p.path, firstLine(e))
		}
	}
	cold := NewStore(nil, db, db)
	m := NewMachineWithOptions(MachineOptions{Store: cold, Output: io.Discard})
	m.PreprocessAllFilesAndSaveBlockNodes()
	m.Release()
	for _, st := range []Store{warm, cold} {
		if r := cwCall(st, "gno.land/r/demo/cwrb", "Len"); r != "(1 int)" {
			t.Fatalf("Len = %s", r)
		}
	}
}
