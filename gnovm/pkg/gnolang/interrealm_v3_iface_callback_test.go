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

// icbPkg is one package of a test case: path, "0.10" or "0.9", and its source.
type icbPkg struct{ path, ver, body string }

// icbRun deploys pkgs in order, then calls Do(cur) of the last one.
// It returns "deploy <path>: <msg>", "run: <msg>", or "ok: <result>".
func icbRun(pkgs ...icbPkg) string {
	db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	st := NewStore(nil, db, db)
	for _, p := range pkgs {
		name := p.path[strings.LastIndex(p.path, "/")+1:]
		mod := GenGnoModV3(p.path)
		if p.ver == "0.9" {
			mod = GenGnoModLatest(p.path)
		}
		mp := &std.MemPackage{Type: MPUserProd, Name: name, Path: p.path, Files: []*std.MemFile{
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
	var res string
	err := func() (err string) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Sprint(r)
			}
		}()
		m := NewMachineWithOptions(MachineOptions{PkgPath: last.path, Store: st, Output: io.Discard})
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

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

// A plain interface may carry a lent callback (a scoped func with plain
// parameters and results). These cases pin who can then make it write.
func TestInterrealmV3PlainIfaceCallback(t *testing.T) {
	const (
		libP   = "gno.land/p/demo/lib"
		lib9P  = "gno.land/p/demo/lib9"
		farP   = "gno.land/p/demo/far"
		vicP   = "gno.land/r/demo/vic"
		evilP  = "gno.land/r/demo/evil"
		impLib = "import \"" + libP + "\"\n"
		impVic = "import \"" + vicP + "\"\n"
		impFar = "import \"" + farP + "\"\n"
		imp9   = "import \"" + lib9P + "\"\n"
	)
	lib := icbPkg{libP, "0.10", `
type It interface{ Each(cb scoped func(int)) }
type L struct{ xs []int }
func New() *L { return &L{xs: []int{1, 2}} }
func (l *L) Each(cb scoped func(int)) { for _, x := range l.xs { cb(x) } }
`}
	// vic lets its caller pick the object and writes its own state per item.
	vic := icbPkg{vicP, "0.10", impLib + `var n int
func Prime(cur realm, t lib.It) { t.Each(func(i int) { n += i }) }
func N() int { return n }
`}
	// vicLocal only collects into a local, then stores the total itself.
	vicLocal := icbPkg{vicP, "0.10", impLib + `var n int
func Prime(cur realm, t lib.It) { k := 0; t.Each(func(i int) { k += i }); n += k }
func N() int { return n }
`}
	far := func(ver, cbType string) icbPkg {
		return icbPkg{farP, ver, "type Q struct{}\nfunc (q *Q) Each(cb " + cbType + ") { cb(1); cb(1000) }\nfunc NewQ() *Q { return &Q{} }\n"}
	}
	useFar := impVic + impFar + "func Do(cur realm) int { vic.Prime(cross(cur), far.NewQ()); return vic.N() }\n"
	const roVic = "gno.land/r/demo/vic's code was entered without crossing and is read-only"
	const notLent = "cannot be lent a callback: it is gno 0.9 code or declares that parameter without scoped"
	// A method that hands the callback back instead of calling it.
	giver := func(ver string) icbPkg {
		return icbPkg{lib9P, ver, `type G struct{ f func(int) }
func (g *G) Each(cb func(int)) { g.f = cb }
type H struct{ F func(int) }
func (h H) Each(cb func(int)) {}
func Wrap(cb func(int)) any { return cb }
`}
	}
	// vicGive returns what the object made of its callback; Visit calls a value.
	vicGive := icbPkg{vicP, "0.10", `var n int
type Seq interface{ Map(f scoped func(int)) any }
func Give(cur realm, s Seq) any { return s.Map(func(i int) { n += i }) }
func Visit(cur realm, f func(int)) { f(100) }
func N() int { return n }
`}
	mapper := func(ver, cbType string) icbPkg {
		return icbPkg{farP, ver, "type M struct{}\nfunc (M) Map(f " + cbType + ") any { return f }\n"}
	}
	replay := impVic + impFar + "func Do(cur realm) int { f := vic.Give(cross(cur), far.M{}).(func(int)); vic.Visit(cross(cur), f); return vic.N() }\n"
	cases := []struct {
		name string
		pkgs []icbPkg
		want string
	}{
		{"own object, callback writes own state", []icbPkg{lib, {vicP, "0.10", impLib + "var n int\nvar t lib.It = lib.New()\nfunc Do(cur realm) int { t.Each(func(i int) { n += i }); return n }\n"}}, "ok: (3 int)"},
		{"read-only function, callback fills a local", []icbPkg{lib, {vicP, "0.10", impLib + "func use(t lib.It) int { s := 0; t.Each(func(i int) { s += i }); return s }\nfunc Do(cur realm) int { return use(lib.New()) }\n"}}, "ok: (3 int)"},
		{"caller passes an object of a library vic imports", []icbPkg{lib, vic, {evilP, "0.10", impLib + impVic + "func Do(cur realm) int { vic.Prime(cross(cur), lib.New()); return vic.N() }\n"}}, "ok: (3 int)"},
		{"caller passes an object of a library vic does not import", []icbPkg{lib, vic, far("0.10", "scoped func(int)"), {evilP, "0.10", useFar}}, "run: " + roVic},
		{"the same, vic only fills a local", []icbPkg{lib, vicLocal, far("0.10", "scoped func(int)"), {evilP, "0.10", useFar}}, "ok: (1001 int)"},
		{"the same, library not checked (0.9)", []icbPkg{lib, vic, far("0.9", "func(int)"), {evilP, "0.9", useFar}}, notLent},
		{"checked code cannot pass off a keeping method as lent", []icbPkg{lib, vic, far("0.9", "func(int)"), {evilP, "0.10", useFar}}, "has incompatible mut/scoped parameter qualifier"},
		{"a realm cannot offer the method", []icbPkg{lib, vic, {evilP, "0.10", impLib + impVic + "type E struct{}\nfunc (e *E) Each(cb scoped func(int)) { cb(1) }\nfunc Do(cur realm) int { vic.Prime(cross(cur), &E{}); return vic.N() }\n"}}, "Law B2"},
		{"an unchecked realm's method is not lent the callback", []icbPkg{lib, vic, {evilP, "0.9", impLib + impVic + "type E struct{}\nfunc (e *E) Each(cb func(int)) { cb(1) }\nfunc Do(cur realm) int { vic.Prime(cross(cur), &E{}); return vic.N() }\n"}}, notLent},
		{"an unchecked library's method is not lent the callback", []icbPkg{lib, vic, giver("0.9"), {evilP, "0.9", impVic + imp9 + "func Do(cur realm) int { vic.Prime(cross(cur), &lib9.G{}); return vic.N() }\n"}}, notLent},
		{"unchecked code cannot hand the callback back for a replay", []icbPkg{vicGive, mapper("0.9", "func(int)"), {evilP, "0.9", replay}}, notLent},
		{"nor can a checked method that takes a plain func", []icbPkg{vicGive, mapper("0.10", "func(int)"), {evilP, "0.9", replay}}, notLent},
		{"a checked method cannot hand a lent callback back", []icbPkg{vicGive, mapper("0.10", "scoped func(int)"), {evilP, "0.9", replay}}, "cannot escape its lexical call frame"},
		{"a method that takes a lent callback also meets a plain func parameter", []icbPkg{lib, {vicP, "0.10", impLib + "type Plain interface{ Each(f func(int)) }\nvar n int\nfunc Do(cur realm) int { var x any = lib.New(); if _, ok := x.(Plain); ok { return 1 }; return 0 }\n"}}, "ok: (1 int)"},
		{"and a callback handed through that interface is read-only", []icbPkg{lib, {vicP, "0.10", impLib + "type Plain interface{ Each(f func(int)) }\nvar n int\nfunc Do(cur realm) int { var p Plain = lib.New(); p.Each(func(i int) { n += i }); return n }\n"}}, "cannot mutate package global n in read-only"},
		{"a known unchecked function is refused at deploy", []icbPkg{{libP, "0.10", "type Cb scoped func(int)\n"}, {lib9P, "0.9", impLib + "func Keep(cb lib.Cb) any { return cb }\n"}, {vicP, "0.10", imp9 + "var n int\nfunc Do(cur realm) int { lib9.Keep(func(i int) { n += i }); return n }\n"}}, "deploy gno.land/r/demo/vic: gno.land/r/demo/vic/vic.gno:4:26-59: interrealm v3: gno.land/p/demo/lib9"},
		{"a lent callback is not forwarded to an unchecked func value", []icbPkg{giver("0.9"), {vicP, "0.10", imp9 + "var n int\nvar hook func(cb scoped func(int)) any\nvar kept any\nfunc each(cb scoped func(int)) { kept = hook(cb) }\nfunc Do(cur realm) int { hook = lib9.Wrap; each(func(i int) { n += i }); return n }\n"}}, "cannot escape its lexical call frame"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := icbRun(tc.pkgs...); !strings.Contains(got, tc.want) {
				t.Errorf("got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}
