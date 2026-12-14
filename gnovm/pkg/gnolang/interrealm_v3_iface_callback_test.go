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
	keeper9 := icbPkg{lib9P, "0.9", `type S struct{ cb func(int) }
func (s *S) Each(cb func(int)) { s.cb = cb; cb(1) }
func (s *S) Fire(i int) { s.cb(i) }
`}
	const roVic = "gno.land/r/demo/vic's code was entered without crossing and is read-only"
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
		{"the same, library not checked (0.9)", []icbPkg{lib, vic, far("0.9", "func(int)"), {evilP, "0.9", useFar}}, "run: " + roVic},
		{"checked code cannot pass off a keeping method as lent", []icbPkg{lib, vic, far("0.9", "func(int)"), {evilP, "0.10", useFar}}, "has incompatible mut/scoped parameter qualifier"},
		{"a realm cannot offer the method", []icbPkg{lib, vic, {evilP, "0.10", impLib + impVic + "type E struct{}\nfunc (e *E) Each(cb scoped func(int)) { cb(1) }\nfunc Do(cur realm) int { vic.Prime(cross(cur), &E{}); return vic.N() }\n"}}, "Law B2"},
		{"an unchecked realm's method runs the callback read-only", []icbPkg{lib, vic, {evilP, "0.9", impLib + impVic + "type E struct{}\nfunc (e *E) Each(cb func(int)) { cb(1) }\nfunc Do(cur realm) int { vic.Prime(cross(cur), &E{}); return vic.N() }\n"}}, "run: " + roVic},
		{"an unchecked realm's method cannot keep the callback", []icbPkg{lib, vic, {evilP, "0.9", impLib + impVic + "type E struct{ cb func(int) }\nfunc (e *E) Each(cb func(int)) { e.cb = cb }\nfunc Do(cur realm) int { e := &E{}; vic.Prime(cross(cur), e); e.cb(100); return vic.N() }\n"}}, "run: gno.land/r/demo/evil's code was entered without crossing and is read-only"},
		{"an unchecked library's method cannot keep the callback", []icbPkg{lib, vic, keeper9, {evilP, "0.9", impVic + imp9 + "func Do(cur realm) int { s := &lib9.S{}; vic.Prime(cross(cur), s); s.Fire(100); return vic.N() }\n"}}, "run: cannot modify object owned by another realm from library code"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := icbRun(tc.pkgs...); !strings.Contains(got, tc.want) {
				t.Errorf("got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}
