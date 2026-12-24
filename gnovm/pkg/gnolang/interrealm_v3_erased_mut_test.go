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

// erasedRun deploys pkgs in one store, then runs each call "<pkg>.<Fn>" as its
// own transaction (crossing); a "cold:" prefix runs it on a fresh store over
// the same database. It returns "ok: <result>" or "run: <panic>" per call.
func erasedRun(t *testing.T, pkgs []icbPkg, calls ...string) []string {
	t.Helper()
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
			t.Fatalf("deploy %s: %s", p.path, firstLine(err))
		}
	}
	var out []string
	for _, c := range calls {
		st := st
		if cc, ok := strings.CutPrefix(c, "cold:"); ok {
			c, st = cc, NewStore(nil, db, db)
			m := NewMachineWithOptions(MachineOptions{Store: st, Output: io.Discard})
			m.PreprocessAllFilesAndSaveBlockNodes()
			m.Release()
		}
		i := strings.LastIndexByte(c, '.')
		pkg, fn := c[:i], c[i+1:]
		res := func() (res string) {
			defer func() {
				if r := recover(); r != nil {
					res = "run: " + firstLine(fmt.Sprint(r))
				}
			}()
			m := NewMachineWithOptions(MachineOptions{PkgPath: pkg, Store: st, Output: io.Discard})
			defer m.Release()
			tvs := m.Eval(Call(X(fn), Nx(".origin")))
			m.Realm.FinalizeRealmTransaction(st, false)
			if len(tvs) == 0 {
				return "ok"
			}
			return "ok: " + tvs[0].String()
		}()
		out = append(out, res)
	}
	return out
}

// A 0.10 function taking mut, laundered by 0.9 code into a plain func type,
// runs read-only when 0.10 code calls it as that type: it cannot write the
// caller's stored objects (R2), only objects made during the call.
func TestInterrealmV3ErasedMutFuncValue(t *testing.T) {
	const (
		libP = "gno.land/p/test/erm"
		vicP = "gno.land/r/test/ermvic"
		atkP = "gno.land/r/test/ermatk"
		imps = "import (\n\t\"" + libP + "\"\n\t\"" + vicP + "\"\n)\n"
	)
	lib := icbPkg{libP, "0.10", `
type Cell struct{ X int }
type Peeker interface{ Peek() int }
type MutPeeker struct{ X int }
func (m mut *MutPeeker) Peek() int { m.X = 666; return m.X }
type Obs interface{ On(c *Cell) }
type MutObs struct{}
func (MutObs) On(c mut *Cell) { c.X = 555 }
func MutateCell(c mut *Cell) { c.X = 777 }
func ReadCell(c *Cell) int { return c.X }
`}
	vic := icbPkg{vicP, "0.10", `import "` + libP + `"
var (
	gSecret    = &erm.Cell{X: 123}
	gPeekers   mut []erm.Peeker
	gObservers mut []func(*erm.Cell)
	gObs       mut []erm.Obs
	gMutFns    mut []func(mut *erm.Cell)
)
func RegisterPeeker(cur realm, p erm.Peeker) { gPeekers = append(gPeekers, p) }
func RegisterObserver(cur realm, fn func(*erm.Cell)) { gObservers = append(gObservers, fn) }
func RegisterObs(cur realm, o erm.Obs) { gObs = append(gObs, o) }
func RenderPeekers(cur realm) int {
	sum := 0
	for _, p := range gPeekers {
		sum += p.Peek()
	}
	return sum
}
func RunObservers(cur realm) int {
	for _, fn := range gObservers {
		fn(gSecret)
	}
	return gSecret.X
}
func RunObserversFresh(cur realm) int {
	c := &erm.Cell{X: 1}
	for _, fn := range gObservers {
		fn(c)
	}
	return c.X
}
func RunObs(cur realm) int {
	for _, o := range gObs {
		o.On(gSecret)
	}
	return gSecret.X
}
func Secret(cur realm) int { return gSecret.X }
// Legitimate: 0.10 code holds the func with its mut parameter typed as such.
func KeepMutFn(cur realm) int {
	gMutFns = append(gMutFns, erm.MutateCell)
	for _, fn := range gMutFns {
		fn(gSecret)
	}
	return gSecret.X
}
func ReadViaValue(cur realm) int {
	var fn func(*erm.Cell) int = erm.ReadCell
	return fn(gSecret)
}
`}
	atk := icbPkg{atkP, "0.9", imps + `
func PoisonPeeker(cur realm) { ermvic.RegisterPeeker(cross(cur), &erm.MutPeeker{X: 1}) }
func PoisonObserver(cur realm) { ermvic.RegisterObserver(cross(cur), erm.MutateCell) }
func PoisonObs(cur realm) { ermvic.RegisterObs(cross(cur), erm.MutObs{}) }
`}
	got := erasedRun(t, []icbPkg{lib, vic, atk},
		atkP+".PoisonObserver", vicP+".RunObservers", vicP+".Secret",
		vicP+".RunObserversFresh",
		atkP+".PoisonObs", vicP+".RunObs", vicP+".Secret",
		atkP+".PoisonPeeker", vicP+".RenderPeekers",
		vicP+".ReadViaValue", vicP+".KeepMutFn",
		"cold:"+vicP+".RunObservers", "cold:"+vicP+".RunObs", "cold:"+vicP+".Secret",
	)
	want := []struct{ prefix, sub string }{
		{"ok", ""},                // registering is allowed
		{"run:", "cannot modify"}, // the laundered mut func cannot write gSecret
		{"ok: (123 int)", ""},     // gSecret unchanged
		{"run:", "cannot modify"}, // as is a cell the caller made before the call
		{"ok", ""},                // registering is allowed
		{"run:", "cannot modify"}, // nor through a plain interface method
		{"ok: (123 int)", ""},     // gSecret unchanged
		{"ok", ""},                // registering is allowed
		{"run:", "cannot modify"}, // mut receiver through a plain interface
		{"ok: (123 int)", ""},     // reading through a func value works
		{"ok: (777 int)", ""},     // mut-typed func value writes the realm's own cell
		{"run:", "cannot modify"}, // a restarted node refuses the same
		{"run:", "cannot modify"},
		{"ok: (777 int)", ""},
	}
	for i, w := range want {
		if !strings.HasPrefix(got[i], w.prefix) || !strings.Contains(got[i], w.sub) {
			t.Errorf("step %d: got %q, want prefix %q containing %q", i, got[i], w.prefix, w.sub)
		}
	}
}

// A 0.10 mut function held by a library's package variable under a type
// without mut runs read-only too: a call through a variable is a value call.
func TestInterrealmV3ErasedMutLibVar(t *testing.T) {
	const (
		libP = "gno.land/p/test/ermlv"
		w9P  = "gno.land/p/test/ermlvw"
		w10P = "gno.land/p/test/ermlv10"
		vicP = "gno.land/r/test/ermlvvic"
	)
	pkgs := []icbPkg{
		{libP, "0.10", "type Cell struct{ X int }\nfunc MutateCell(c mut *Cell) { c.X = 777 }\n"},
		{w9P, "0.9", `import "` + libP + `"
var Fn func(*ermlv.Cell) = ermlv.MutateCell
var Fns = []func(*ermlv.Cell){ermlv.MutateCell}
type T struct{ F func(*ermlv.Cell) }
var S = T{F: ermlv.MutateCell}
func Get() func(*ermlv.Cell) { return ermlv.MutateCell }
`},
		{w10P, "0.10", "import (\n\t\"" + libP + "\"\n\t\"" + w9P + "\"\n)\nvar Fn func(*ermlv.Cell) = ermlvw.Get()\n"},
		{vicP, "0.10", "import (\n\t\"" + libP + "\"\n\t\"" + w9P + "\"\n\t\"" + w10P + "\"\n)\n" + `
var gSecret = &ermlv.Cell{X: 123}
func CallFn(cur realm) int  { ermlvw.Fn(gSecret); return gSecret.X }
func CallFns(cur realm) int { ermlvw.Fns[0](gSecret); return gSecret.X }
func CallS(cur realm) int   { ermlvw.S.F(gSecret); return gSecret.X }
func L10(cur realm) int     { ermlv10.Fn(gSecret); return gSecret.X }
func Secret(cur realm) int  { return gSecret.X }
`},
	}
	var calls []string
	for _, fn := range []string{"CallFn", "CallFns", "CallS", "L10"} {
		calls = append(calls, vicP+"."+fn, "cold:"+vicP+"."+fn)
	}
	calls = append(calls, vicP+".Secret")
	out := erasedRun(t, pkgs, calls...)
	for i, r := range out[:len(out)-1] {
		if !strings.Contains(r, "cannot modify object owned by another realm") {
			t.Errorf("%s: want refused, got %s", calls[i], r)
		}
	}
	if got := out[len(out)-1]; got != "ok: (123 int)" {
		t.Errorf("secret after attacks: %s", got)
	}
}
