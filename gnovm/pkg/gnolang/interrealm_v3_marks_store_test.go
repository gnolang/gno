package gnolang

import (
	"io"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

// The mut/scoped marks of a stored value's type are saved with it: a fresh
// Store answers every assertion as the store that deployed the package did.
func TestInterrealmV3TypeMarksSurviveStore(t *testing.T) {
	t.Parallel()

	const libPath = "gno.land/p/demo/keepp"
	const path = "gno.land/r/demo/keep"
	const src = `package keep

import "gno.land/p/demo/keepp"

type T struct{ F int }
type L []mut *T
type R []mut R
type I interface{ M() }

func f1() mut *T                       { return nil }
func f2() *T                           { return nil }
func f3() mut []mut *T                 { return nil }
func f4() mut L                        { return nil }
func f5() mut R                        { return nil }
func f6() struct{ p mut *T }           { return struct{ p mut *T }{} }
func f7() mut map[string]mut *T        { return nil }
func f9() mut any                      { return nil }
func f10() mut I                       { return nil }
func f11() mut interface{ M() }        { return nil }
func f12() L                           { return nil }

type B struct{ V int }

func (b mut *B) add(d int) { b.V += d }

type adder interface{ mut add(int) }

// An unnamed struct keeps its embedded mut field, so add stays promoted.
var box mut any = &struct{ mut *B }{&B{}}

var vs = []any{f1, f2, f3, f4, f5, f6, f7, keepp.F8, f9, f10, f11, f12}

func bit(ok bool) string {
	if ok {
		return "1"
	}
	return "0"
}

// Probe asserts every stored func to each spelling; one bit per pair.
func Probe(cur realm) string {
	out := ""
	for _, v := range vs {
		_, a := v.(func() mut *T)
		_, b := v.(func() *T)
		_, c := v.(func() mut []mut *T)
		_, d := v.(func() mut []*T)
		_, e := v.(func() mut L)
		_, f := v.(func() L)
		_, g := v.(func() mut R)
		_, h := v.(func() R)
		_, i := v.(func() struct{ p mut *T })
		_, j := v.(func() struct{ p *T })
		_, k := v.(func() mut map[string]mut *T)
		_, l := v.(func() mut map[string]*T)
		_, m := v.(func(scoped func()))
		_, n := v.(func(func()))
		_, o := v.(func() mut any)
		_, p := v.(func() any)
		_, q := v.(func() mut I)
		_, r := v.(func() I)
		_, s := v.(func() mut interface{ M() })
		_, u := v.(func() interface{ M() })
		out += bit(a) + bit(b) + bit(c) + bit(d) + bit(e) + bit(f) + bit(g) + bit(h) + bit(i) + bit(j) +
			bit(k) + bit(l) + bit(m) + bit(n) + bit(o) + bit(p) + bit(q) + bit(r) + bit(s) + bit(u) + "\n"
	}
	_, w := box.(mut adder)
	return out + bit(w) + "\n"
}
`
	tm2Store := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	st1 := NewStore(nil, tm2Store, tm2Store)
	require.Empty(t, wgDeploy(st1, &std.MemPackage{
		Type: MPUserProd,
		Name: "keepp",
		Path: libPath,
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3(libPath)},
			{Name: "keepp.gno", Body: "package keepp\n\nfunc F8(cb scoped func()) {}\n"},
		},
	}))
	require.Empty(t, wgDeploy(st1, &std.MemPackage{
		Type: MPUserProd,
		Name: "keep",
		Path: path,
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3(path)},
			{Name: "keep.gno", Body: src},
		},
	}))
	probe := func(st Store) string {
		m := NewMachineWithOptions(MachineOptions{PkgPath: path, Store: st, Output: io.Discard})
		defer m.Release()
		return m.Eval(Call(X("Probe"), Nx(".origin")))[0].GetString()
	}
	// Each func matches its own spelling and no other.
	want := "" +
		"10000000000000000000\n" + // f1
		"01000000000000000000\n" + // f2
		"00100000000000000000\n" + // f3
		"00001000000000000000\n" + // f4
		"00000010000000000000\n" + // f5
		"00000000100000000000\n" + // f6
		"00000000001000000000\n" + // f7
		"00000000000010000000\n" + // f8
		"00000000000000100000\n" + // f9
		"00000000000000001000\n" + // f10
		"00000000000000000010\n" + // f11
		"00000100000000000000\n" + // f12
		"1\n" //                       box
	require.Equal(t, want, probe(st1))

	st2 := NewStore(nil, tm2Store, tm2Store)
	mBoot := NewMachineWithOptions(MachineOptions{Store: st2, Output: io.Discard})
	mBoot.PreprocessAllFilesAndSaveBlockNodes()
	mBoot.Release()
	require.Equal(t, want, probe(st2))
}
