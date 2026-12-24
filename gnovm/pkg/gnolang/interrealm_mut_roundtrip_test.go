package gnolang

import (
	"fmt"
	"io"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
)

// TestMutRoundtrip generates type shapes carrying mut/scoped marks, declares
// each in a 0.10 library, writes through it from a 0.10 realm, and checks a
// warm node (one store) and a cold one (restarted between deploys and before
// the call) agree on deploy verdicts, call results and every printed type.

// rtShape is a type X with marks, declared in lib. In wr/rd/ctl, x has type X
// and "$" is how the code names lib ("" in lib, "lib." elsewhere).
type rtShape struct {
	name   string
	decls  string // extra lib declarations
	rhs    string // X's type, marks included
	x0     string // X0, the unmarked control type; default rhs without its top "mut "
	newx   string // a fresh value assignable to X; "@" is the target type's name
	new0   string // a value assignable to X0; default newx
	wr, rd string // write one step through x; read back an int
	ctl    string // control writer through x of type X0; default wr
	alias  bool   // alias kind only (a defined X loses T's methods)
}

var rtShapes = []rtShape{
	{name: "ptr", rhs: "mut *Rec", newx: "&Rec{}", wr: "x.N++", rd: "return x.N"},
	{name: "slice", rhs: "mut []int", newx: "[]int{0}", wr: "x[0]++", rd: "return x[0]"},
	{name: "slice_slice", rhs: "mut []mut []int", newx: "[]mut []int{{0}}", wr: "x[0][0]++", rd: "return x[0][0]"},
	{name: "map_val", rhs: "mut map[string]mut *Rec", newx: `map[string]mut *Rec{"k": &Rec{}}`, wr: `x["k"].N++`, rd: `return x["k"].N`},
	{name: "map_map", rhs: "mut map[string]mut map[string]int", newx: `map[string]mut map[string]int{"k": {"v": 0}}`, wr: `x["k"]["v"]++`, rd: `return x["k"]["v"]`},
	{name: "map_key", rhs: "mut map[mut *Rec]bool", newx: "map[mut *Rec]bool{&Rec{}: true}",
		wr: "for k := range x {\n\t\tk.N++\n\t}", rd: "n := 0\n\tfor k := range x {\n\t\tn = k.N\n\t}\n\treturn n"},
	{name: "iface", decls: "type Incer interface{ mut Inc() }\n\nfunc (r mut *Rec) Inc() { r.N++ }",
		rhs: "mut Incer", newx: "&Rec{}", new0: "@(New())", wr: "x.Inc()", rd: "return x.(*$Rec).N"},
	{name: "iface_mixed", decls: "type Counter interface {\n\tGet() int\n\tmut Inc()\n}\n\nfunc (r *Rec) Get() int { return r.N }\n\nfunc (r mut *Rec) Inc() { r.N++ }",
		rhs: "mut Counter", newx: "&Rec{}", new0: "@(New())", wr: "x.Inc()", rd: "return x.Get()"},
	{name: "any_assert", decls: "func Poke(x mut any) {\n\tp := x.(mut *Rec)\n\tp.N++\n}", rhs: "mut any", newx: "&Rec{}",
		wr: "$Poke(x)", rd: "return x.(*$Rec).N"},
	{name: "array_elem", rhs: "mut *[2]mut *Rec", newx: "&[2]mut *Rec{&Rec{}, &Rec{}}", wr: "x[1].N++", rd: "return x[1].N"},
	{name: "slice_iface", decls: "type Incer interface{ mut Inc() }\n\nfunc (r mut *Rec) Inc() { r.N++ }",
		rhs: "mut []mut Incer", newx: "[]mut Incer{&Rec{}}", wr: "x[0].Inc()", rd: "return x[0].(*$Rec).N"},
	{name: "iface_scoped_param", decls: "type W = mut interface{ mut Walk(f scoped func(p mut *Rec)) }\n\ntype Box struct{ R mut *Rec }\n\nfunc (b mut *Box) Walk(f scoped func(p mut *Rec)) { f(b.R) }",
		rhs: "W", x0: "W", newx: "&Box{R: &Rec{}}", wr: "x.Walk(func(p mut *$Rec) { p.N++ })", rd: "return x.(*$Box).R.N",
		ctl: "x.Walk(func(p *$Rec) { p.N++ })"},
	{name: "struct_array", decls: "type V struct{ A [1]mut *Rec }", rhs: "mut *V", newx: "&V{A: [1]mut *Rec{&Rec{}}}", wr: "x.A[0].N++", rd: "return x.A[0].N"},
	{name: "struct_field", decls: "type S struct{ P mut *Rec }", rhs: "mut *S", newx: "&S{P: &Rec{}}", wr: "x.P.N++", rd: "return x.P.N"},
	{name: "func_param_result", decls: "type H struct {\n\tR mut *Rec\n\tF func(r mut *Rec) mut *Rec\n}\n\nfunc id(r mut *Rec) mut *Rec { return r }",
		rhs: "mut *H", newx: "&H{R: &Rec{}, F: id}", wr: "x.F(x.R).N++", rd: "return x.R.N"},
	{name: "method_recv", decls: "type T []int\n\nfunc (t mut T) Bump() { t[0]++ }", rhs: "mut T", x0: "T", newx: "T{0}",
		wr: "x.Bump()", rd: "return x[0]", alias: true},
	{name: "method_ptr_recv", decls: "type B struct{ N int }\n\nfunc (b mut *B) Bump() { b.N++ }", rhs: "mut *B", newx: "&B{}",
		wr: "x.Bump()", rd: "return x.N", alias: true},
	{name: "rec_slice", decls: "type L []mut L", rhs: "mut L", x0: "L", newx: "@{nil}",
		wr: "x[0] = append(x[0], nil)", rd: "return len(x[0])"},
	{name: "rec_struct", decls: "type Node struct {\n\tN    int\n\tNext mut *Node\n}", rhs: "mut *Node", newx: "&Node{Next: &Node{}}",
		wr: "x.Next.N++", rd: "return x.Next.N"},
	{name: "rec_alias", decls: "type RL []RM\n\ntype RM = mut RL", rhs: "RM", x0: "RL", newx: "@{nil}",
		wr: "x[0] = append(x[0], nil)", rd: "return len(x[0])"},
	{name: "scoped_alias", decls: "type Visit = scoped func(p mut *Rec)\n\nfunc Apply(r mut *Rec, f Visit) { f(r) }",
		rhs: "mut *Rec", x0: "mut *Rec", newx: "&Rec{}", wr: "$Apply(x, func(p mut *$Rec) { p.N++ })", rd: "return x.N",
		ctl: "$Apply(x, func(p *$Rec) { p.N++ })"},
	{name: "scoped_defined", decls: "type Visit scoped func(p mut *Rec)\n\nfunc Apply(r mut *Rec, f Visit) { f(r) }",
		rhs: "mut *Rec", x0: "mut *Rec", newx: "&Rec{}", wr: "$Apply(x, func(p mut *$Rec) { p.N++ })", rd: "return x.N",
		ctl: "$Apply(x, func(p *$Rec) { p.N++ })"},
	{name: "scoped_in_func", decls: "type H2 struct {\n\tR mut *Rec\n\tE func(r mut *Rec, f scoped func(p mut *Rec))\n}\n\nfunc apply(r mut *Rec, f scoped func(p mut *Rec)) { f(r) }",
		rhs: "mut *H2", newx: "&H2{R: &Rec{}, E: apply}", wr: "x.E(x.R, func(p mut *$Rec) { p.N++ })", rd: "return x.R.N"},
}

// Kinds: how lib names the shape. namedmut puts the mark on a named type
// (`type X = mut T0`), the form the realm.go fillType fix is about.
var rtKinds = []string{"alias", "defined", "namedmut", "nameddef"}

// Vias: how the realm reaches X. far re-exports lib.X; farmut is an alias in
// another package of `mut lib.T0`.
var rtVias = []string{"direct", "far", "farmut"}

const (
	rtLib  = "gno.land/p/rt/lib"
	rtFar  = "gno.land/p/rt/far"
	rtVic  = "gno.land/r/rt/vic"
	rtVic0 = "gno.land/r/rt/vic0"
)

type rtScen struct {
	id                  string
	lib, far, vic, vic0 string // sources; far "" when unused
}

func rtSub(s, q string) string { return strings.ReplaceAll(s, "$", q) }

func rtBuild(sh rtShape, kind, via string) (*rtScen, bool) {
	top := strings.HasPrefix(sh.rhs, "mut ")
	named := kind == "namedmut" || kind == "nameddef"
	if (named && (!top || sh.alias || sh.x0 != "")) || (sh.alias && kind != "alias") {
		return nil, false
	}
	if via == "farmut" && kind != "namedmut" {
		return nil, false
	}
	x0 := sh.x0
	if x0 == "" {
		x0 = strings.TrimPrefix(sh.rhs, "mut ")
	}
	var lib strings.Builder
	lib.WriteString("package lib\n\ntype Rec struct{ N int }\n")
	if sh.decls != "" {
		lib.WriteString("\n" + sh.decls + "\n")
	}
	switch kind {
	case "alias":
		fmt.Fprintf(&lib, "\ntype X = %s\n\ntype X0 = %s\n", sh.rhs, x0)
	case "defined":
		fmt.Fprintf(&lib, "\ntype X %s\n\ntype X0 %s\n", sh.rhs, x0)
	case "namedmut":
		fmt.Fprintf(&lib, "\ntype T0 %s\n\ntype X = mut T0\n\ntype X0 = T0\n", x0)
	case "nameddef":
		fmt.Fprintf(&lib, "\ntype T0 %s\n\ntype X mut T0\n\ntype X0 T0\n", x0)
	}
	new0 := sh.new0
	if new0 == "" {
		new0 = sh.newx
	}
	fmt.Fprintf(&lib, "\nfunc New() X {\n\tvar x X = %s\n\treturn x\n}\n", strings.ReplaceAll(sh.newx, "@", "X"))
	fmt.Fprintf(&lib, "\nfunc New0() X0 {\n\tvar x X0 = %s\n\treturn x\n}\n", strings.ReplaceAll(new0, "@", "X0"))
	fmt.Fprintf(&lib, "\nfunc Put(x X) {\n\t%s\n}\n", rtSub(sh.wr, ""))

	q, imports := "lib", `import "gno.land/p/rt/lib"`
	far := ""
	if via != "direct" {
		q, imports = "far", "import (\n\t\"gno.land/p/rt/far\"\n\t\"gno.land/p/rt/lib\"\n)"
		x := "lib.X"
		if via == "farmut" {
			x = "mut lib.T0"
		}
		far = fmt.Sprintf(`package far

import "gno.land/p/rt/lib"

type X = %s

type X0 = lib.X0

func New() X { return lib.New() }

func New0() X0 { return lib.New0() }

func Put(x X) { lib.Put(x) }
`, x)
	}
	r := strings.NewReplacer("Q.", q+".", "IMPORTS", imports)
	vicT := `package vic

IMPORTS

var _ = lib.Rec{}

type wrap struct{ x Q.X }

var g Q.X = Q.New()

var w = &wrap{x: Q.New()}

func put(x Q.X) {
	WR
}

func get(x Q.X) int {
	RD
}

func Set(cur realm) int {
	put(g)
	put(w.x)
	Q.Put(g)
	return get(g)*10 + get(w.x)
}

func Get(cur realm) int { return get(g)*10 + get(w.x) }
`
	vic := strings.NewReplacer("WR", rtSub(sh.wr, "lib."), "RD", rtSub(sh.rd, "lib.")).Replace(r.Replace(vicT))
	ctl := sh.ctl
	if ctl == "" {
		ctl = sh.wr
	}
	vic0T := `package vic0

IMPORTS

var _ = lib.Rec{}

var g Q.X0 = Q.New0()

func put(x Q.X0) {
	WR
}

func Set(cur realm) int {
	put(g)
	return 1
}
`
	vic0 := strings.NewReplacer("WR", rtSub(ctl, "lib.")).Replace(r.Replace(vic0T))
	return &rtScen{id: sh.name + "." + kind + "." + via, lib: lib.String(), far: far, vic: vic, vic0: vic0}, true
}

// rtOut is what one node observed.
type rtOut struct {
	deploy map[string]string // path -> "ok" or refusal
	set    string            // vic.Set
	get    string            // vic.Get, next transaction
	set0   string            // vic0.Set (control)
	decl   map[string]string // path -> printed types in the deploying transaction
	after  map[string]string // path -> printed types in a fresh transaction at the end
}

func rtCatch(f func()) (res string) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(runtime.Error); ok {
				res = "GOPANIC: " + firstLine(fmt.Sprint(r))
				return
			}
			res = firstLine(fmt.Sprint(r))
			if res == "" {
				res = fmt.Sprintf("(%T)", r)
			}
		}
	}()
	f()
	return ""
}

// rtDeep prints t with its marks, then each named type it reaches: its base
// and its methods, with marks.
func rtDeep(t Type) string {
	var b strings.Builder
	b.WriteString(qualTypeString(t))
	seen := map[string]bool{}
	var walk func(t Type)
	walk = func(t Type) {
		switch ct := t.(type) {
		case *DeclaredType:
			k := qualTypeString(ct)
			if seen[k] || ct.PkgPath == ".uverse" {
				return
			}
			seen[k] = true
			fmt.Fprintf(&b, "\n\t\t%s := %s", k, qualTypeString(ct.Base))
			if c := ct.Canonical(); c != ct {
				// Methods are looked up on the canonical type; a clone's own
				// copy is stale when taken before they were declared.
				walk(ct.Base)
				walk(c)
				return
			}
			for _, m := range ct.Methods {
				fv, _ := m.V.(*FuncValue)
				name, ft := Name("?"), Type(nil)
				if fv != nil {
					name, ft = fv.Name, fv.Type
				}
				fmt.Fprintf(&b, "\n\t\t%s.%s: %s | %s", k, name, qualTypeString(m.T), qualTypeString(ft))
			}
			walk(ct.Base)
			for _, m := range ct.Methods {
				walk(m.T)
			}
		case *PointerType:
			walk(ct.Elt)
		case *ArrayType:
			walk(ct.Elt)
		case *SliceType:
			walk(ct.Elt)
		case *MapType:
			walk(ct.Key)
			walk(ct.Value)
		case *StructType:
			for _, f := range ct.Fields {
				walk(f.Type)
			}
		case *FuncType:
			for _, p := range ct.Params {
				walk(p.Type)
			}
			for _, p := range ct.Results {
				walk(p.Type)
			}
		case *InterfaceType:
			for _, m := range ct.Methods {
				walk(m.Type)
			}
		}
	}
	walk(t)
	return b.String()
}

// rtForms prints every package-level name of pv: a type's form, or a value's
// stored and static types.
func rtForms(st Store, pv *PackageValue) (out string) {
	if e := rtCatch(func() {
		pn := pv.GetPackageNode(st)
		var lines []string
		for _, n := range pn.GetBlockNames() {
			if strings.HasPrefix(string(n), ".") || n == "_" {
				continue
			}
			tv := pv.GetValueAt(st, pn.GetPathForName(st, n))
			if tt, ok := tv.V.(TypeValue); ok {
				lines = append(lines, fmt.Sprintf("type %s: %s", n, rtDeep(tt.Type)))
				continue
			}
			lines = append(lines, fmt.Sprintf("%s: %s\n\tstatic: %s", n, rtDeep(tv.T), rtDeep(pn.GetStaticTypeOf(st, n))))
		}
		sort.Strings(lines)
		out = strings.Join(lines, "\n")
	}); e != "" {
		return "PANIC printing: " + e
	}
	return out
}

func rtMemPkg(path, src string) *std.MemPackage {
	name := path[strings.LastIndex(path, "/")+1:]
	return &std.MemPackage{Type: MPUserProd, Name: name, Path: path, Files: []*std.MemFile{
		{Name: "gnomod.toml", Body: GenGnoModV3(path)}, {Name: name + ".gno", Body: src},
	}}
}

// rtExec runs one scenario as a node would, each deploy and call its own
// transaction. cold restarts the node after the libraries and again before
// the calls, so the realm deploys over, and runs from, a reloaded store.
func rtExec(s *rtScen, cold bool) rtOut {
	o := rtOut{deploy: map[string]string{}, decl: map[string]string{}, after: map[string]string{}}
	db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	st := NewStore(nil, db, db)
	stored := false // a store with no package never yields from IterMemPackage
	restart := func() {
		if !stored {
			return
		}
		st = NewStore(nil, db, db)
		if e := rtCatch(func() {
			m := NewMachineWithOptions(MachineOptions{Store: st, Output: io.Discard})
			defer m.Release()
			m.PreprocessAllFilesAndSaveBlockNodes()
		}); e != "" {
			o.deploy["restart"] = "PANIC: " + e
		}
	}
	tx := func(f func(ts TransactionStore)) string {
		cw := db.CacheWrap()
		ts := st.BeginTransaction(cw, cw, nil, nil)
		ts.ClearObjectCache()
		if e := rtCatch(func() { f(ts) }); e != "" {
			return e
		}
		ts.Write()
		cw.Write()
		return ""
	}
	tcCache := TypeCheckCache{}
	deploy := func(path, src string) {
		mp := rtMemPkg(path, src)
		res := tx(func(ts TransactionStore) {
			if _, err := TypeCheckMemPackage(mp, TypeCheckOptions{Getter: ts, Mode: TCLatestStrict, Cache: tcCache, ProdOnly: true}); err != nil {
				panic("typecheck: " + err.Error())
			}
			m := NewMachineWithOptions(MachineOptions{Store: ts, Output: io.Discard})
			defer m.Release()
			_, pv := m.RunMemPackage(mp, true)
			o.decl[path] = rtForms(ts, pv)
		})
		if res == "" {
			res, stored = "ok", true
		}
		o.deploy[path] = res
	}
	call := func(path, fn string) (out string) {
		if o.deploy[path] != "ok" {
			return "-"
		}
		e := tx(func(ts TransactionStore) {
			m := NewMachineWithOptions(MachineOptions{PkgPath: path, Store: ts, Output: io.Discard})
			defer m.Release()
			tvs := m.Eval(Call(X(fn), Nx(".origin")))
			if m.Realm != nil {
				m.Realm.FinalizeRealmTransaction(ts, false)
			}
			out = tvs[0].String()
		})
		if e != "" {
			return "PANIC: " + e
		}
		return out
	}
	paths := []string{rtLib}
	deploy(rtLib, s.lib)
	if s.far != "" {
		paths = append(paths, rtFar)
		deploy(rtFar, s.far)
	}
	if cold {
		restart()
	}
	paths = append(paths, rtVic, rtVic0)
	deploy(rtVic, s.vic)
	deploy(rtVic0, s.vic0)
	if cold {
		restart()
	}
	o.set = call(rtVic, "Set")
	o.get = call(rtVic, "Get")
	o.set0 = call(rtVic0, "Set")
	tx(func(ts TransactionStore) {
		for _, p := range paths {
			if o.deploy[p] != "ok" {
				continue
			}
			o.after[p] = rtForms(ts, ts.GetPackage(p, false))
		}
	})
	return o
}

func rtGenerate() []*rtScen {
	var out []*rtScen
	for _, sh := range rtShapes {
		for _, k := range rtKinds {
			for _, v := range rtVias {
				if s, ok := rtBuild(sh, k, v); ok {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

func TestMutRoundtrip(t *testing.T) {
	for _, s := range rtGenerate() {
		t.Run(s.id, func(t *testing.T) {
			w, c := rtExec(s, false), rtExec(s, true)
			var errs []string
			bad := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
			for _, p := range []string{"restart", rtLib, rtFar, rtVic, rtVic0} {
				if w.deploy[p] != c.deploy[p] {
					bad("deploy %s: warm %q, cold %q", p, w.deploy[p], c.deploy[p])
				}
				if w.decl[p] != w.after[p] && w.deploy[p] == "ok" {
					bad("types of %s, warm: as deployed\n%s\nafter reload\n%s", p, w.decl[p], w.after[p])
				}
				if w.after[p] != c.after[p] {
					bad("types of %s: warm\n%s\ncold\n%s", p, w.after[p], c.after[p])
				}
			}
			if w.set != c.set || w.get != c.get || w.set0 != c.set0 {
				bad("calls: warm Set=%s Get=%s ctl=%s; cold Set=%s Get=%s ctl=%s", w.set, w.get, w.set0, c.set, c.get, c.set0)
			}
			// Expected outcome on both nodes: the marked realm writes, the control is refused.
			for _, o := range []struct {
				name string
				r    rtOut
			}{{"warm", w}, {"cold", c}} {
				r := o.r
				for _, p := range []string{rtLib, rtFar} {
					if d, ok := r.deploy[p]; ok && d != "ok" {
						bad("%s: want %s deployed, got %q", o.name, p, d)
					}
				}
				if r.deploy[rtVic] != "ok" || r.set != "(21 int)" || r.get != "(21 int)" {
					bad("%s: want vic deployed, Set and Get 21; got deploy %q Set %s Get %s", o.name, r.deploy[rtVic], r.set, r.get)
				}
				if r.deploy[rtVic0] == "ok" && !strings.HasPrefix(r.set0, "PANIC") {
					bad("%s: control writes through a non-mut X0 and was not refused: Set=%s", o.name, r.set0)
				}
			}
			t.Logf("warm: Set=%s control: deploy=%s Set=%s", w.set, firstLine(w.deploy[rtVic0]), w.set0)
			if len(errs) > 0 {
				t.Errorf("%s\n==== lib\n%s\n==== far\n%s\n==== vic\n%s\n==== vic0\n%s", strings.Join(errs, "\n"), s.lib, s.far, s.vic, s.vic0)
			}
		})
	}
}
