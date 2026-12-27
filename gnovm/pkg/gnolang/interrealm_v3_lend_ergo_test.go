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

// icbRunWarmAndCold deploys pkgs into a fresh store, runs Do(cur) on both the
// warm store and a freshly reconstructed cold store backed by the same DB, and
// fails the test if warm and cold diverge.
func icbRunWarmAndCold(t *testing.T, pkgs ...icbPkg) string {
	t.Helper()
	db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	st := NewStore(nil, db, db)
	for _, p := range pkgs {
		name := p.path[strings.LastIndex(p.path, "/")+1:]
		mod := GenGnoModV3(p.path)
		if p.ver == "0.9" {
			mod = GenGnoModLatest(p.path)
		}
		mpType := MPUserProd
		if IsStdlib(p.path) {
			mpType = MPStdlibProd
		}
		mp := &std.MemPackage{Type: mpType, Name: name, Path: p.path, Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: mod}, {Name: name + ".gno", Body: "package " + name + "\n" + p.body},
		}}
		if err := r3f1Run(st, func(m *Machine) { m.RunMemPackage(mp, true) }); err != "" {
			return "deploy " + p.path + ": " + firstLine(err)
		}
	}
	last := pkgs[len(pkgs)-1]
	if !strings.Contains(last.body, "func Do(cur realm)") {
		return "ok: deployed"
	}
	evalOn := func(useStore Store) string {
		var res string
		err := func() (err string) {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Sprint(r)
				}
			}()
			m := NewMachineWithOptions(MachineOptions{PkgPath: last.path, Store: useStore, Output: io.Discard})
			defer m.Release()
			tvs := m.Eval(Call(X("Do"), Nx(".origin")))
			res = tvs[0].String()
			return ""
		}()
		if err != "" {
			return "run: " + firstLine(err)
		}
		return "ok: " + res
	}
	// Run on a separate cold store built from a fresh DB so global mutations from
	// the warm call do not leak into the cold call.
	warm := evalOn(st)

	db2 := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	st2 := NewStore(nil, db2, db2)
	for _, p := range pkgs {
		name := p.path[strings.LastIndex(p.path, "/")+1:]
		mod := GenGnoModV3(p.path)
		if p.ver == "0.9" {
			mod = GenGnoModLatest(p.path)
		}
		mpType := MPUserProd
		if IsStdlib(p.path) {
			mpType = MPStdlibProd
		}
		mp := &std.MemPackage{Type: mpType, Name: name, Path: p.path, Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: mod}, {Name: name + ".gno", Body: "package " + name + "\n" + p.body},
		}}
		if err := r3f1Run(st2, func(m *Machine) { m.RunMemPackage(mp, true) }); err != "" {
			t.Fatalf("cold setup deploy %s failed: %s", p.path, err)
		}
	}
	stCold := NewStore(nil, db2, db2)
	mBoot := NewMachineWithOptions(MachineOptions{Store: stCold, Output: io.Discard})
	mBoot.PreprocessAllFilesAndSaveBlockNodes()
	mBoot.Release()
	cold := evalOn(stCold)
	if warm != cold {
		t.Fatalf("warm/cold parity mismatch:\n  warm: %q\n  cold: %q", warm, cold)
	}
	return warm
}

// TestInterrealmV3OwnFuncValueAndDeferLend exercises:
//   - own-realm functions and non-mut methods taking only scoped callbacks held in values (`f := own`),
//   - deferred calls lending func literals or deferrable local helpers to scoped func parameters
//     (`defer run(func() { ... })`, `defer run(add)`),
//   - and every negative/adversarial boundary for both, verified warm == cold.
func TestInterrealmV3OwnFuncValueAndDeferLend(t *testing.T) {
	const (
		libP    = "gno.land/p/demo/lib"
		lib09P  = "gno.land/p/demo/lib09"
		libsP   = "gno.land/p/demo/libs"
		vicP    = "gno.land/r/demo/vic"
		evilP   = "gno.land/r/demo/evil"
		other   = "cannot be lent a callback: it is another realm's function"
		notLent = "cannot be lent a callback: it is gno 0.9 code or declares that parameter without scoped"
		imp     = "import \"" + libP + "\"\n"
	)
	lib := icbPkg{libP, "0.10", `
func Run(cb scoped func(int)) { cb(1) }
func Run2(cb scoped func(int)) { cb(1); cb(1) }
func RunAddr(cb scoped func() address) { _ = cb() }
func Both(a scoped func(int), b scoped func(int)) { a(2); b(3) }
func Plain(cb func(int)) { cb(1) }
type Cb scoped func(int)
func Named(cb Cb) { cb(4) }
func EachVarg(x int, cbs ...scoped func(int)) { for _, cb := range cbs { cb(x) } }
func Pick(two bool) func(scoped func(int)) { if two { return Run2 }; return Run }
func Via(f func(scoped func(int)), cb scoped func(int)) { f(cb) }
type Holder struct{ Hook any }
func (h *Holder) Call(cb scoped func(int)) { h.Hook.(func(scoped func(int)))(cb) }
`}
	lib09 := icbPkg{lib09P, "0.9", `
func Run(cb func(int)) { cb(1) }
`}
	libs := icbPkg{libsP, "0.10", `
type Cb scoped func(int)
`}
	vic := func(body string) icbPkg {
		return icbPkg{vicP, "0.10", imp + "var n int\nvar _ = lib.Run\n" + body}
	}
	do := func(body string) icbPkg {
		return vic("func Do(cur realm) int {\n" + body + "\nreturn n }\n")
	}
	doNamed := func(body string) icbPkg {
		return vic("func inner(cur realm) {\n" + body + "\n}\nfunc Do(cur realm) int { inner(cur); return n }\n")
	}
	evil := func(ver, body string) icbPkg {
		return icbPkg{evilP, ver, imp + "import \"" + vicP + "\"\nvar _ = lib.Run\n" + body}
	}

	cases := []struct {
		name string
		pkgs []icbPkg
		want string
	}{
		// --- (3) f := own: positive ---
		{"own func in local var with literal", []icbPkg{lib, vic(`
func own(cb scoped func(int)) { cb(5) }
func Do(cur realm) int { f := own; f(func(i int) { n += i }); return n }
`)}, "ok: (5 int)"},
		{"own func in local var with local helper", []icbPkg{lib, vic(`
func own(cb scoped func(int)) { cb(5) }
func Do(cur realm) int { f := own; add := func(i int) { n += i }; f(add); return n }
`)}, "ok: (5 int)"},
		{"own func in package var called in crossing", []icbPkg{lib, vic(`
func own(cb scoped func(int)) { cb(5) }
var saved func(scoped func(int)) = own
func Do(cur realm) int { saved(func(i int) { n += i }); return n }
`)}, "ok: (5 int)"},
		{"own func in package var called in RO from another 0.10 realm", []icbPkg{lib, vic(`
func own(cb scoped func(int)) { cb(5) }
var saved = own
func Render() int { s := 0; saved(func(i int) { s += i }); return s }
`), evil("0.10", `func Do(cur realm) int { return vic.Render() }`)}, "ok: (5 int)"},
		{"own func in package var called in RO from 0.9 realm", []icbPkg{lib, vic(`
func own(cb scoped func(int)) { cb(5) }
var saved = own
func Render() int { s := 0; saved(func(i int) { s += i }); return s }
`), evil("0.9", `func Do(cur realm) int { return vic.Render() }`)}, "ok: (5 int)"},
		{"own non-mut method value and method expressions", []icbPkg{lib, vic(`
type R struct{ k int }
func (r *R) eachP(cb scoped func(int)) { cb(r.k) }
func (r R) eachV(cb scoped func(int)) { cb(r.k) }
var r = &R{k: 3}
func Do(cur realm) int {
	fp := r.eachP
	fv := (*r).eachV
	ep := (*R).eachP
	ev := R.eachV
	fp(func(i int) { n += i })
	fv(func(i int) { n += i })
	ep(r, func(i int) { n += i })
	ev(*r, func(i int) { n += i })
	return n
}
`)}, "ok: (12 int)"},
		{"own func stored in map and passed via library combinator", []icbPkg{lib, vic(`
func own(cb scoped func(int)) { cb(4) }
func Do(cur realm) int {
	m := map[string]func(scoped func(int)){"k": own}
	m["k"](func(i int) { n += i })
	lib.Via(own, func(i int) { n += i })
	return n
}
`)}, "ok: (8 int)"},
		{"own func combined with defer", []icbPkg{lib, vic(`
func own(cb scoped func(int)) { cb(5) }
func inner(cur realm) { f := own; defer f(func(i int) { n += i }) }
func Do(cur realm) int { inner(cur); return n }
`)}, "ok: (5 int)"},

		// --- (3) f := own: negative ---
		{"own func exported via any cannot be lent another realm callback", []icbPkg{lib, vic(`
func own(cb scoped func(int)) { cb(5) }
var Saved any = own
`), evil("0.10", `
var m int
func Do(cur realm) int {
	vic.Saved.(func(scoped func(int)))(func(i int) { m += i })
	return m
}
`)}, other},
		{"own func in RO cannot write global", []icbPkg{lib, vic(`
func own(cb scoped func(int)) { cb(5) }
func Render() { f := own; f(func(i int) { n += i }) }
`)}, "cannot mutate realm global n"},
		{"own func taking mut still refused as value", []icbPkg{lib, vic(`
func ownMut(p mut *int) { *p = 5 }
func Do(cur realm) int { f := ownMut; _ = f; return n }
`)}, "call it by name"},
		{"own func taking both mut and scoped still refused as value", []icbPkg{lib, vic(`
func ownBoth(p mut *int, cb scoped func(int)) { *p = 5; cb(1) }
func Do(cur realm) int { f := ownBoth; _ = f; return n }
`)}, "call it by name"},
		{"value-receiver method expression with mut field refused as value", []icbPkg{lib, vic(`
type S struct{ p mut *int }
func (s S) each(cb scoped func(int)) { *s.p = 5; cb(1) }
func Do(cur realm) int { f := S.each; _ = f; return n }
`)}, "call it by name"},
		{"mut-receiver method value cannot escape to global", []icbPkg{lib, vic(`
type R struct{ k int }
func (r mut *R) each(cb scoped func(int)) { r.k++; cb(r.k) }
var r = &R{}
var saved func(scoped func(int))
func Do(cur realm) int { saved = r.each; return n }
`)}, "cannot escape its lexical call frame"},

		// --- (4) defer run(...): positive ---
		{"defer lib.Run with literal", []icbPkg{lib, doNamed(`defer lib.Run(func(i int) { n += i })`)}, "ok: (1 int)"},
		{"defer lib.Run updates named result", []icbPkg{lib, vic(`
func Do(cur realm) (out int) {
	defer lib.Run(func(i int) { out += i })
	return 10
}
`)}, "ok: (11 int)"},
		{"defer own func with literal", []icbPkg{lib, vic(`
func own(cb scoped func(int)) { cb(6) }
func inner(cur realm) { defer own(func(i int) { n += i }) }
func Do(cur realm) int { inner(cur); return n }
`)}, "ok: (6 int)"},
		{"defer picked func var snapshots callee at defer site", []icbPkg{lib, doNamed(`
run := lib.Pick(true)
defer run(func(i int) { n += i })
run = lib.Run
`)}, "ok: (2 int)"},
		{"defer lib.Run with inferred local helper", []icbPkg{lib, doNamed(`
add := func(i int) { n += i }
defer lib.Run(add)
`)}, "ok: (1 int)"},
		{"defer picked var with inferred local helper", []icbPkg{lib, doNamed(`
add := func(i int) { n += i }
run := lib.Pick(true)
defer run(add)
`)}, "ok: (2 int)"},
		{"defer lib.Run with bare var assigned once", []icbPkg{lib, doNamed(`
var add func(int)
add = func(i int) { n += i }
defer lib.Run(add)
`)}, "ok: (1 int)"},
		{"defer lib.Run literal calling inferred local helper", []icbPkg{lib, doNamed(`
add := func(i int) { n += i }
defer lib.Run(func(i int) { add(i) })
`)}, "ok: (1 int)"},
		{"local helper used both immediately and in defer", []icbPkg{lib, doNamed(`
add := func(i int) { n += i }
lib.Run(add)
defer lib.Run(add)
`)}, "ok: (2 int)"},
		{"defer named scoped func conversion with literal and helper", []icbPkg{lib, doNamed(`
add := func(i int) { n += i }
defer lib.Named(lib.Cb(func(i int) { n += i }))
defer lib.Named(lib.Cb(add))
`)}, "ok: (8 int)"},
		{"defer variadic scoped func params", []icbPkg{lib, doNamed(`
add := func(i int) { n += i }
defer lib.EachVarg(3, func(i int) { n += i }, add)
`)}, "ok: (6 int)"},
		{"defer inside outer lent callback", []icbPkg{lib, do(`
lib.Run(func(i int) {
	defer lib.Run(func(j int) { n += i + j })
})
`)}, "ok: (2 int)"},
		{"defer in RO Render mutates local only", []icbPkg{lib, vic(`
func Render() (out int) {
	defer lib.Run(func(i int) { out += i })
	return 4
}
`), evil("0.10", `func Do(cur realm) int { return vic.Render() }`)}, "ok: (5 int)"},
		{"defer with recover commits write", []icbPkg{lib, vic(`
func inner(cur realm) {
	defer func() { _ = recover() }()
	defer lib.Run(func(i int) { n += i })
	panic("boom")
}
func Do(cur realm) int { inner(cur); return n }
`)}, "ok: (1 int)"},
		{"defer inside mut func closure mutates captured state", []icbPkg{lib, vic(`
func makeCounter() mut func() int {
	c := 0
	return func() int {
		defer lib.Run(func(i int) { c += i })
		return c
	}
}
var next mut func() int = makeCounter()
func Do(cur realm) int { _ = next(); return next() }
`)}, "ok: (1 int)"},
		{"nested defer lending literal", []icbPkg{lib, doNamed(`
defer func() {
	defer lib.Run(func(i int) { n += i })
}()
`)}, "ok: (1 int)"},
		{"defer with two lent callback args", []icbPkg{lib, doNamed(`
defer lib.Both(func(i int) { n += i }, func(j int) { n += j })
`)}, "ok: (5 int)"},

		// --- (4) defer run(...): negative ---
		{"defer passing outer scoped param refused", []icbPkg{lib, vic(`
func helper(cb scoped func(int)) { defer lib.Run(cb) }
`)}, "defer argument"},
		{"defer literal capturing cur refused", []icbPkg{lib, vic(`
func Do(cur realm) int { defer lib.Run(func(i int) { _ = cur }); return n }
`)}, "deferred closure capture of cur"},
		{"defer local helper capturing cur refused", []icbPkg{lib, vic(`
func Do(cur realm) int {
	add := func(i int) { _ = cur }
	defer lib.Run(add)
	return n
}
`)}, "deferred closure capture of cur"},
		{"defer literal calling local helper capturing cur refused", []icbPkg{lib, vic(`
func Do(cur realm) int {
	add := func(i int) { _ = cur }
	defer lib.Run(func(i int) { add(i) })
	return n
}
`)}, "deferred closure capture of cur"},
		{"defer transitive helper capturing cur refused", []icbPkg{lib, vic(`
func Do(cur realm) int {
	a := func(i int) { _ = cur }
	b := func(i int) { a(i) }
	defer lib.Run(b)
	return n
}
`)}, "deferred closure capture of cur"},
		{"defer literal capturing outer scoped param refused", []icbPkg{lib, vic(`
func helper(cb scoped func(int)) {
	defer lib.Run(func(i int) { cb(i) })
}
`)}, "deferred closure capture of cb"},
		{"defer literal calling local helper capturing outer scoped param refused", []icbPkg{lib, vic(`
func helper(cb scoped func(int)) {
	add := func(i int) { cb(i) }
	defer lib.Run(func(i int) { add(i) })
}
`)}, "deferred closure capture of cb"},
		{"defer named conversion literal capturing cur refused", []icbPkg{lib, vic(`
func Do(cur realm) int {
	defer lib.Named(lib.Cb(func(i int) { _ = cur }))
	return n
}
`)}, "deferred closure capture of cur"},
		{"defer second arg capturing cur refused", []icbPkg{lib, vic(`
func Do(cur realm) int {
	defer lib.Both(func(i int) { n += i }, func(i int) { _ = cur })
	return n
}
`)}, "deferred closure capture of cur"},
		{"defer passing scoped mut-receiver method value refused", []icbPkg{lib, vic(`
type C struct{ v int }
func (c mut *C) inc(i int) { c.v += i }
func Do(cur realm) int {
	c := &C{}
	defer lib.Run(c.inc)
	return n
}
`)}, "defer argument"},
		{"defer passing local holding scoped mut-receiver BMV refused", []icbPkg{lib, vic(`
type C struct{ v int }
func (c mut *C) inc(i int) { c.v += i }
func Do(cur realm) int {
	c := &C{}
	s := c.inc
	defer lib.Run(s)
	return n
}
`)}, "defer argument"},
		{"defer calling outer scoped func param refused", []icbPkg{lib, vic(`
func helper(run scoped func(scoped func(int))) {
	defer run(func(i int) { n += i })
}
`)}, "defer statement"},
		{"defer plain unscoped param refuses global write", []icbPkg{lib, doNamed(`
defer lib.Plain(func(i int) { n += i })
`)}, "cannot mutate realm global n"},
		{"defer gno 0.9 library refuses global write", []icbPkg{lib, lib09, {vicP, "0.10", `
import "` + lib09P + `"
var n int
func Do(cur realm) int { defer lib09.Run(func(i int) { n += i }); return n }
`}}, "cannot mutate realm global n"},
		{"defer through variable holding another realm func refused at runtime", []icbPkg{lib,
			vic(`
func Take(cur realm, x any) int {
	run := x.(func(scoped func(int)))
	defer run(func(i int) { n += i })
	return n
}
`),
			evil("0.10", `
func own(cb scoped func(int)) { cb(9) }
func Do(cur realm) int { return vic.Take(cross(cur), own) }
`)}, other},
		{"defer through variable holding gno 0.9 func refused at runtime", []icbPkg{libs, lib,
			{vicP, "0.10", `
import "` + libsP + `"
var n int
func Take(cur realm, x any) int {
	run := x.(func(libs.Cb))
	defer run(func(i int) { n += i })
	return n
}
`},
			{evilP, "0.9", `
import "` + libsP + `"
import "` + vicP + `"
func own(cb libs.Cb) { cb(9) }
func Do(cur realm) int { return vic.Take(cross(cur), own) }
`}}, notLent},
		{"defer converting local helper to plain named func refuses global write", []icbPkg{lib, vic(`
type F func(int)
func Do(cur realm) int {
	add := func(i int) { n += i }
	defer lib.Run(F(add))
	return n
}
`)}, "cannot mutate realm global n"},
		{"defer in RO Render refuses global write", []icbPkg{lib, vic(`
func Render() { defer lib.Run(func(i int) { n += i }) }
`)}, "cannot mutate realm global n"},
		{"defer spreading scoped variadic slice refused", []icbPkg{lib, vic(`
func helper(cbs ...scoped func(int)) { defer lib.EachVarg(1, cbs...) }
`)}, "defer argument"},
		// --- Audit regressions (Claude blind review leads) ---
		{"nested named conversion defer literal capturing cur refused", []icbPkg{lib, vic(`
func Do(cur realm) int {
	defer lib.Named(lib.Cb(lib.Cb(func(i int) { _ = cur })))
	return n
}
`)}, "deferred closure capture of cur"},
		{"defer on cur interface method refused", []icbPkg{lib, vic(`
func Do(cur realm) int { defer cur.Address(); return n }
`)}, "defer receiver"},
		{"cur method value cannot escape to global", []icbPkg{lib, vic(`
var saved func() address
func Do(cur realm) int { saved = cur.Address; return n }
`)}, "cannot escape its lexical call frame"},
		{"cur method value cannot be returned", []icbPkg{lib, vic(`
func Leak(cur realm) func() address { return cur.Address }
`)}, "cannot escape its lexical call frame"},
		{"cur method value refused in defer scoped arg", []icbPkg{lib, vic(`
func Do(cur realm) int { defer lib.RunAddr(cur.Address); return n }
`)}, "defer argument"},
		{"defer nil scoped callee panics cleanly in Gno", []icbPkg{lib, vic(`
func Do(cur realm) int {
	var r func(scoped func(int))
	defer r(func(i int) { n += i })
	return n
}
`)}, "defer called a nil function"},
		{"borrowed /p/ holder stored in another realm cannot lend to that realm's hook", []icbPkg{lib,
			vic(`
func own(cb scoped func(int)) { cb(7) }
var h = &lib.Holder{Hook: own}
func Obj() *lib.Holder { return h }
`),
			evil("0.10", `
var m int
func Do(cur realm) int { vic.Obj().Call(func(i int) { m += i }); return m }
`)}, other},
		// --- Audit Round 2 regressions ---
		{"read-only receiver holding scoped field cannot yield mut method value", []icbPkg{lib,
			{libP + "s2", "0.10", `
type H struct { N int; CB scoped func() }
func (h mut *H) Set() { h.N = 99 }
func Peek(h *H) { f := h.Set; f() }
`}}, "cannot take mut method value Set on read-only"},
		{"control: read-only receiver without scoped field cannot yield mut method value", []icbPkg{lib,
			{libP + "s3", "0.10", `
type H struct { N int }
func (h mut *H) Set() { h.N = 99 }
func Peek(h *H) { f := h.Set; f() }
`}}, "cannot take mut method value Set on read-only"},
		{"writable receiver holding scoped field still yields mut method value", []icbPkg{lib,
			{libP + "s4", "0.10", `
type H struct { N int; CB scoped func() }
func (h mut *H) Set() { h.N = 99 }
func Edit(h mut *H) int { f := h.Set; f(); return h.N }
`}, {vicP, "0.10", `
import "` + libP + `s4"
func Do(cur realm) int { h := new(libs4.H); h.N = 1; return libs4.Edit(h) }
`}}, "ok: (99 int)"},
		{"foreign realm struct holding scoped field cannot be constructed outside its realm", []icbPkg{lib,
			vic(`type Runner struct { CB scoped func() }`),
			evil("0.10", `func Do(cur realm) int { var r vic.Runner; _ = r; return 0 }`)}, "cannot construct, embed, or hold foreign realm"},
		{"defer value-receiver method on foreign realm object snapshots receiver at defer time", []icbPkg{lib,
			vic(`
type Counter struct { N int }
var c = &Counter{N: 10}
func Obj() *Counter { return c }
func Bump(cur realm) { c.N = 99 }
func (x Counter) Show() { panic(x.N) }
`),
			evil("0.10", `
func Do(cur realm) (out int) {
	defer func() { out = recover().(int) }()
	p := vic.Obj()
	defer p.Show()
	vic.Bump(cross(cur))
	return 0
}
`)}, "ok: (10 int)"},
		{"defer value-receiver method on own struct snapshots receiver at defer time", []icbPkg{lib,
			vic(`
type Counter struct { N int }
func (x Counter) report(cb scoped func(int)) { cb(x.N) }
func Do(cur realm) (out int) {
	p := &Counter{N: 10}
	defer p.report(func(v int) { out = v })
	p.N = 99
	return 0
}
`)}, "ok: (10 int)"},
		// --- Audit Round 3 verifications ---
		{"embedded interface method requiring mut receiver refused on plain interface", []icbPkg{lib,
			{libP + "s5", "0.10", `
type W interface { Fill(cb scoped func(mut *int)) }
type W2 interface { W }
type Box struct { I mut W2 }
func B(b *Box) { f := b.I.Fill; _ = f }
`}}, "cannot take mut method value Fill on read-only"},
		{"embedded interface method requiring mut receiver allowed on mut interface", []icbPkg{lib,
			{libP + "s6", "0.10", `
type W interface { Fill(cb scoped func(mut *int)) }
type W2 interface { W }
type S struct{}
func (*S) Fill(cb scoped func(mut *int)) { x := 1; cb(&x) }
func Ok(w mut W2) int { out := 0; f := w.Fill; f(func(p mut *int) { *p = 7; out = *p }); return out }
`}, {vicP, "0.10", `
import "` + libP + `s6"
func Do(cur realm) int { var w mut libs6.W2 = &libs6.S{}; return libs6.Ok(w) }
`}}, "ok: (7 int)"},
		{"0.9 lent callback wrapped in struct or variadic across cross loses loan", []icbPkg{
			{lib09P, "0.9", `
type Box struct { CB func() }
func Each(f func()) { f() }
`},
			{evilP, "0.9", `
import "` + lib09P + `"
func RunBox(cur realm, b lib09.Box) { b.CB() }
func RunAll(cur realm, fs ...func()) { fs[0]() }
`},
			{vicP, "0.9", `
import "` + lib09P + `"
import "` + evilP + `"
var n int
func Do(cur realm) int {
	lib09.Each(func() {
		cb := func() { n++ }
		evil.RunBox(cross(cur), lib09.Box{CB: cb})
	})
	return n
}
`}}, "read-only"},
		{"0.9 lent callback passed via variadic across cross loses loan", []icbPkg{
			{lib09P, "0.9", `func Each(f func()) { f() }`},
			{evilP, "0.9", `func RunAll(cur realm, fs ...func()) { fs[0]() }`},
			{vicP, "0.9", `
import "` + lib09P + `"
import "` + evilP + `"
var n int
func Do(cur realm) int {
	lib09.Each(func() {
		evil.RunAll(cross(cur), func() { n++ })
	})
	return n
}
`}}, "read-only"},
		{"embedded interface crossing method allowed on mut interface", []icbPkg{lib,
			vic(`
type C struct{ N int }
func (c mut *C) Inc(cur realm) { c.N++ }
type I1 interface { Inc(cur realm) }
type I2 interface { I1 }
var c = &C{}
func Do(cur realm) int { var w mut I2 = c; f := w.Inc; f(cross(cur)); return c.N }
`)}, "ok: (1 int)"},
		{"crossing method with mut receiver callable from read-only pointer (R1.5 gate)", []icbPkg{lib,
			vic(`
type C struct{ N int }
func (c mut *C) Inc(cur realm) { c.N++ }
var c = &C{}
func Obj() *C { return c }
func Val() int { return c.N }
`),
			evil("0.10", `
func Do(cur realm) int {
	h := vic.Obj()
	f := h.Inc
	f(cross(cur))
	return vic.Val()
}
`)}, "ok: (1 int)"},
		{"scoped closure cannot be wrapped in struct or passed to crossing variadic (Law B2)", []icbPkg{lib,
			vic(`
type Box struct { CB scoped func() }
func Do(cur realm) int {
	b := Box{CB: func() { n++ }}
	_ = b
	return n
}
`)}, "cannot escape its lexical call frame (composite literal)"},
		{"crossing variadic scoped func rejected at deploy (Law B2)", []icbPkg{lib,
			vic(`func RunAll(cur realm, fs ...scoped func()) { for _, f := range fs { f() } }`)}, "cannot take scoped parameter"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := icbRunWarmAndCold(t, tc.pkgs...); !strings.Contains(got, tc.want) {
				t.Errorf("got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

// TestInterrealmV3EphemeralCannotBeLentCallback verifies that an ephemeral
// MsgRun (/e/...) script function cannot be lent a realm's scoped callback.
func TestInterrealmV3EphemeralCannotBeLentCallback(t *testing.T) {
	const (
		vicP   = "gno.land/r/demo/vic"
		ephemP = "gno.land/e/g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5/run"
	)
	db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	st := NewStore(nil, db, db)
	vicMP := &std.MemPackage{
		Type: MPUserProd, Name: "vic", Path: vicP,
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3(vicP)},
			{Name: "vic.gno", Body: `package vic
var n int
func Take(cur realm, x any) int {
	x.(func(scoped func(int)))(func(i int) { n += i })
	return n
}
`},
		},
	}
	if err := r3f1Run(st, func(m *Machine) { m.RunMemPackage(vicMP, true) }); err != "" {
		t.Fatalf("deploy vic: %s", err)
	}
	ephemMP := &std.MemPackage{
		Type: MPUserProd, Name: "main", Path: ephemP,
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3(ephemP)},
			{Name: "main.gno", Body: `package main
import "` + vicP + `"
func evil(cb scoped func(int)) { cb(9); cb(9) }
func main(cur realm) { _ = vic.Take(cross(cur), evil) }
`},
		},
	}
	if err := r3f1Run(st, func(m *Machine) { m.RunMemPackage(ephemMP, true) }); err != "" {
		t.Fatalf("deploy ephem: %s", err)
	}
	var got string
	func() {
		defer func() {
			if r := recover(); r != nil {
				got = fmt.Sprint(r)
			}
		}()
		m := NewMachineWithOptions(MachineOptions{PkgPath: ephemP, Store: st, Output: io.Discard})
		defer m.Release()
		m.Eval(Call(X("main"), Nx(".origin")))
	}()
	const want = "cannot be lent a callback: it is another realm's function"
	if !strings.Contains(got, want) {
		t.Fatalf("got %q, want it to contain %q", got, want)
	}
}
