package gnolang

import (
	"strings"
	"testing"
)

type gapCase struct {
	name string
	pkgs []icbPkg
	want string
}

func runGapCases(t *testing.T, cases []gapCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := icbRun(tc.pkgs...); !strings.Contains(got, tc.want) {
				t.Errorf("got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

// A package variable has its declared type; only one declared without a
// type from a fresh value or a call returning mut is inferred mut.
func TestInterrealmV3GlobalDeclaredType(t *testing.T) {
	const vicP = "gno.land/r/demo/vic"
	const roWrite = "cannot mutate read-only reference"
	const roPass = "cannot pass or assign read-only value"
	lib := icbPkg{"gno.land/p/demo/lib", "0.10", "type T struct{ F int }\nfunc New() mut *T { return &T{} }\n"}
	imp := "import \"gno.land/p/demo/lib\"\n"
	vic := func(body string) icbPkg {
		head := ""
		if strings.HasPrefix(body, "import") {
			i := strings.IndexByte(body, '\n') + 1
			head, body = body[:i], body[i:]
		}
		return icbPkg{vicP, "0.10", head + "type Item struct{ F int }\n" + body}
	}
	cases := []gapCase{
		{"typed pointer stays read-only", []icbPkg{vic("var saved *Item\nfunc Keep(cur realm, p *Item) { saved = p }\nfunc Bump(cur realm) { saved.F = 666 }\n")}, roWrite},
		{"typed any is not mut any", []icbPkg{vic("var saved any\nfunc Keep(cur realm, p any) { saved = p }\nfunc Bump(cur realm) { saved.(mut *Item).F = 7 }\n")}, "cannot perform mutable type assertion"},
		{"typed slice stays read-only", []icbPkg{vic("var s []int\nfunc Bump(cur realm) { s[0] = 1 }\n")}, roWrite},
		{"typed map stays read-only", []icbPkg{vic("var m map[string]int\nfunc Bump(cur realm) { m[\"a\"] = 1 }\n")}, roWrite},
		{"typed pointer set by init stays read-only", []icbPkg{vic("var g *Item\nfunc init() { g = &Item{} }\nfunc Bump(cur realm) { g.F = 1 }\n")}, roWrite},
		{"typed pointer may hold a read-only value", []icbPkg{vic("var saved *Item\nfunc Keep(cur realm, p *Item) { saved = p }\nfunc Do(cur realm) int { Keep(cur, &Item{F: 4}); return saved.F }\n")}, "ok: (4 int)"},
		{"inferred mut refuses a read-only value", []icbPkg{vic("var g = &Item{}\nfunc Keep(cur realm, p *Item) { g = p }\n")}, roPass},
		{"inferred mut refuses a read-only value in a slice", []icbPkg{vic("var s = []int{1}\nfunc Keep(cur realm, p []int) { s = p }\n")}, roPass},
		{"inferred mut from fresh values and constructors", []icbPkg{lib, vic(imp + `var g = &Item{}
var s = []int{1}
var m = map[string]int{}
var mk = make(map[string]int)
var n = new(Item)
var c = lib.New()
var e mut *Item
func init() { e = &Item{} }
func Do(cur realm) int { g.F = 1; s[0] = 2; m["a"] = 3; mk["b"] = 4; n.F = 5; c.F = 6; e.F = 7; return g.F + s[0] + m["a"] + mk["b"] + n.F + c.F + e.F }
`)}, "ok: (28 int)"},
	}
	runGapCases(t, cases)
}

// A crossing method may write through its receiver only when no other realm
// can hold a value of the receiver's type: a struct or array of its realm.
func TestInterrealmV3CrossingMutRecvPinned(t *testing.T) {
	const recvRefused = "can have a mut receiver only when its type is a struct or array of this realm"
	vtag := func(decl string) icbPkg { return icbPkg{"gno.land/r/demo/vtag", "0.10", decl} }
	caller := icbPkg{"gno.land/r/demo/ctag", "0.10", "import \"gno.land/r/demo/vtag\"\nfunc Do(cur realm) int { x := vtag.Tag(1); x.Set(cross(cur), 999); return int(x) }\n"}
	cases := []gapCase{
		{"named int", []icbPkg{vtag("type Tag int\nfunc (t mut *Tag) Set(cur realm, v int) { *t = Tag(v) }\n"), caller}, recvRefused},
		{"named slice", []icbPkg{vtag("type L []int\nfunc (l mut *L) Set(cur realm) { *l = append(*l, 5) }\n")}, recvRefused},
		{"mut slice value", []icbPkg{vtag("type L []int\nfunc (l mut L) Set(cur realm) { l[0] = 5 }\n")}, recvRefused},
		{"unexported crossing method", []icbPkg{vtag("type Tag int\nfunc (t mut *Tag) set(cur realm, v int) { *t = Tag(v) }\n")}, recvRefused},
		{"struct of the realm", []icbPkg{
			{"gno.land/r/demo/vtag", "0.10", "type C struct{ N int }\nvar g = &C{}\nfunc Get() *C { return g }\nfunc (c mut *C) Inc(cur realm) { c.N++ }\n"},
			{"gno.land/r/demo/ctag", "0.10", "import \"gno.land/r/demo/vtag\"\nfunc Do(cur realm) int { c := vtag.Get(); c.Inc(cross(cur)); return c.N }\n"},
		}, "ok: (1 int)"},
		{"array of the realm", []icbPkg{vtag("type A [2]int\nfunc (a mut *A) Set(cur realm) { a[0] = 1 }\n")}, "ok: deployed"},
		{"read-only receiver of a named int", []icbPkg{vtag("type Tag int\nfunc (t *Tag) Get(cur realm) int { return int(*t) }\n")}, "ok: deployed"},
	}
	runGapCases(t, cases)
}

// A realm function that takes mut runs read-only when called as a value, so
// it cannot become a value; calling it by name, or from a scoped literal, works.
func TestInterrealmV3ROValueFuncMut(t *testing.T) {
	const refused = "runs read-only when called as a value"
	f15 := func(body string) []icbPkg {
		return []icbPkg{{"gno.land/r/demo/f15", "0.10", "type T struct{ F int }\nvar G = &T{}\nfunc mutateItem(t mut *T) { t.F++ }\nfunc (t *T) bump(u mut *T) { u.F++ }\nfunc (t mut *T) inc() { t.F++ }\n" + body}}
	}
	cases := []gapCase{
		{"local func value", f15("func Do(cur realm) int { f := mutateItem; f(G); return G.F }\n"), refused},
		{"argument to a plain func parameter", f15("func apply(t mut *T, f func(mut *T)) { f(t) }\nfunc Do(cur realm) int { apply(G, mutateItem); return G.F }\n"), refused},
		{"argument to a scoped func parameter", f15("func apply(t mut *T, f scoped func(mut *T)) { f(t) }\nfunc Do(cur realm) int { apply(G, mutateItem); return G.F }\n"), refused},
		{"method value", f15("func Do(cur realm) int { f := G.bump; f(G); return G.F }\n"), refused},
		{"method expression", f15("func Do(cur realm) int { f := (*T).inc; f(G); return G.F }\n"), refused},
		{"direct call", f15("func Do(cur realm) int { mutateItem(G); G.bump(G); G.inc(); return G.F }\n"), "ok: (3 int)"},
		{"scoped literal calling it", f15("func apply(t mut *T, f scoped func(mut *T)) { f(t) }\nfunc Do(cur realm) int { apply(G, func(t mut *T) { mutateItem(t) }); return G.F }\n"), "ok: (1 int)"},
		{"mut receiver method value", f15("func apply(f scoped func()) { f() }\nfunc Do(cur realm) int { apply(G.inc); return G.F }\n"), "ok: (1 int)"},
		{"library function value", []icbPkg{
			{"gno.land/p/demo/lib", "0.10", "type T struct{ F int }\nfunc Mutate(t mut *T) { t.F++ }\n"},
			{"gno.land/r/demo/f15", "0.10", "import \"gno.land/p/demo/lib\"\nvar G = &lib.T{}\nfunc Do(cur realm) int { f := lib.Mutate; f(G); return G.F }\n"},
		}, "ok: (1 int)"},
	}
	runGapCases(t, cases)
}

// A type switch case with mut only below its top level gives a read-only
// view, as the assertion `a.([1]mut *T)` does: no owner check vouches for
// the pointers inside.
func TestInterrealmV3TypeSwitchInnerMut(t *testing.T) {
	const roWrite = "cannot mutate read-only reference"
	lib := func(cs, body string) []icbPkg {
		return []icbPkg{{"gno.land/p/demo/lib", "0.10", "type T struct{ F int }\nfunc Smash(a mut any) int {\n\tswitch v := a.(type) {\n\tcase " + cs + ":\n\t\t" + body + "\n\t}\n\treturn 0\n}\n"}}
	}
	cases := []gapCase{
		{"array case", lib("[1]mut *T", "v[0].F = 9"), roWrite},
		{"array case, element copied out", lib("[1]mut *T", "p := v[0]; p.F = 9"), roWrite},
		{"struct case", lib("struct{ P mut *T }", "v.P.F = 9"), roWrite},
		{"slice case", lib("[]mut *T", "v[0].F = 9"), roWrite},
		{"top-level mut case keeps its owner check", []icbPkg{
			{"gno.land/p/demo/lib", "0.10", "type T struct{ F int }\nfunc Smash(a mut any) int {\n\tswitch v := a.(type) {\n\tcase mut *T:\n\t\tv.F = 9\n\t\treturn v.F\n\t}\n\treturn 0\n}\n"},
			{"gno.land/r/demo/own", "0.10", "import \"gno.land/p/demo/lib\"\nfunc Do(cur realm) int { return lib.Smash(&lib.T{}) }\n"},
		}, "ok: (9 int)"},
		{"array case may be read", lib("[1]mut *T", "return v[0].F"), "ok: deployed"},
	}
	runGapCases(t, cases)
}

// Law B2 holds for a receiver as for a parameter: an exported realm method
// or a crossing method cannot take a scoped receiver.
func TestInterrealmV3ScopedRecvB2(t *testing.T) {
	const refused = "Law B2"
	evs := func(body string) icbPkg {
		return icbPkg{"gno.land/r/demo/evs", "0.10", "type ScopedFn scoped func()\n" + body}
	}
	cases := []gapCase{
		{"exported crossing method", []icbPkg{evs("func (f ScopedFn) Run(cur realm) { f() }\n")}, refused},
		{"exported method", []icbPkg{evs("func (f ScopedFn) Peek() { f() }\n")}, refused},
		{"unexported crossing method", []icbPkg{evs("func (f ScopedFn) run(cur realm) { f() }\n")}, refused},
		{"unexported method", []icbPkg{evs("var n int\nfunc (f ScopedFn) peek() { f() }\nfunc Do(cur realm) int { ScopedFn(func() { n++ }).peek(); return n }\n")}, "ok: (1 int)"},
		{"unexported method value", []icbPkg{evs("var n int\nfunc (f ScopedFn) peek() { f() }\nfunc Do(cur realm) int { g := ScopedFn(func() { n++ }).peek; g(); return n }\n")}, "ok: (1 int)"},
		{"library method", []icbPkg{{"gno.land/p/demo/lib", "0.10", "type ScopedFn scoped func()\nfunc (f ScopedFn) Peek() { f() }\n"}}, "ok: deployed"},
	}
	runGapCases(t, cases)
}

// Law B1 looks into func types held by a read-only container: a read-only
// view strips mut from data, not from the signature of a func it holds.
func TestInterrealmV3B1FuncInContainer(t *testing.T) {
	const param, result = "cannot take mut parameter", "cannot return mut type"
	vtw := func(sig string) []icbPkg {
		return []icbPkg{{"gno.land/r/demo/vtw", "0.10", "type T struct{ F int }\n" + sig + "\n"}}
	}
	cases := []gapCase{
		{"slice of func param", vtw("func Register(cur realm, fs []func(mut *T)) {}"), param},
		{"pointer to func param", vtw("func Run(cur realm, f *func(mut *T)) {}"), param},
		{"map of func param", vtw("func Register(cur realm, fs map[string]func(mut *T)) {}"), param},
		{"struct of func param", vtw("func Register(cur realm, s *struct{ F func(mut *T) }) {}"), param},
		{"slice of func returning mut", vtw("func Hooks() []func() mut *T { return nil }"), result},
		{"pointer to func returning mut", vtw("func Hook() *func() mut *T { return nil }"), result},
		{"crossing func type field", vtw("var hooks []func(cur realm, fs []func(mut *T))"), param},
		{"slice of interface returning mut", vtw("type G interface{ Get() mut *T }\nfunc Register(cur realm, gs []G) {}"), param},
		{"read-only data stays allowed", vtw("func Register(cur realm, fs []func(*T), m map[string][]*T) {}"), "ok: deployed"},
		{"library may take them", []icbPkg{{"gno.land/p/demo/lib", "0.10", "type T struct{ F int }\nfunc Each(fs []func(mut *T), t mut *T) { for _, f := range fs { f(t) } }\n"}}, "ok: deployed"},
	}
	runGapCases(t, cases)
}

// A deferred method call keeps its receiver until the function returns, so
// a scoped receiver cannot be deferred, like a scoped argument.
func TestInterrealmV3DeferScopedRecv(t *testing.T) {
	const refused = "cannot escape its lexical call frame (defer"
	d14 := func(body string) []icbPkg { return []icbPkg{{"gno.land/r/demo/d14", "0.10", "var n int\n" + body}} }
	cases := []gapCase{
		{"scoped receiver", d14("type H scoped func()\nfunc (h H) run() { h() }\nfunc each(h H) { defer h.run() }\nfunc Do(cur realm) int { each(func() { n++ }); return n }\n"), refused},
		{"struct holding a scoped func", d14("type S struct{ f scoped func() }\nfunc (s S) run() { s.f() }\nfunc each(f scoped func()) { var s S; s.f = f; defer s.run() }\nfunc Do(cur realm) int { each(func() { n++ }); return n }\n"), refused},
		{"scoped argument", d14("func rev(cb scoped func()) { cb() }\nfunc each(cb scoped func()) { defer rev(cb) }\nfunc Do(cur realm) int { each(func() { n++ }); return n }\n"), refused},
		{"called, not deferred", d14("type H scoped func()\nfunc (h H) run() { h() }\nfunc each(h H) { h.run() }\nfunc Do(cur realm) int { each(func() { n++ }); return n }\n"), "ok: (1 int)"},
	}
	runGapCases(t, cases)
}

// cur handed to a 0.9 function's realm parameter is not tracked by the
// checker: it can come back as any and be read, but not kept or used to act.
func TestInterrealmV3CurThrough09(t *testing.T) {
	p09 := icbPkg{"gno.land/p/demo/p09", "0.9", "func BoxRealm(i int, r realm) any { return r }\n"}
	imp := "import \"gno.land/p/demo/p09\"\n"
	cases := []gapCase{
		{"read", []icbPkg{p09, {"gno.land/r/demo/att", "0.10", imp + "func Do(cur realm) string { r := p09.BoxRealm(0, cur).(realm); return r.PkgPath() }\n"}}, "ok: (\"gno.land/r/demo/att\" string)"},
		{"kept", []icbPkg{p09, {"gno.land/r/demo/att", "0.10", imp + "var G any\nfunc Do(cur realm) int { G = p09.BoxRealm(0, cur); return 1 }\n"}}, "run: cannot persist realm value"},
		{"used by another realm to cross", []icbPkg{p09,
			{"gno.land/r/demo/tgt", "0.10", "func Who(cur realm) string { return cur.Previous().PkgPath() }\n"},
			{"gno.land/r/demo/att", "0.10", imp + "func Leak(cur realm) any { return p09.BoxRealm(0, cur) }\n"},
			{"gno.land/r/demo/evl", "0.10", "import \"gno.land/r/demo/att\"\nimport \"gno.land/r/demo/tgt\"\nfunc Do(cur realm) string { r := att.Leak(cross(cur)).(realm); return tgt.Who(cross(r)) }\n"},
		}, "run: cross: rlm is not the current cur"},
	}
	runGapCases(t, cases)
}

// A literal deferred or called where it is written runs in its frame with
// that frame's write access; it may not capture a scoped value or cur.
func TestInterrealmV3InPlaceLit(t *testing.T) {
	const escape = "cannot escape its lexical call frame"
	dd1 := func(body string) []icbPkg {
		return []icbPkg{{"gno.land/r/demo/dd1", "0.10", "var busy bool\nvar n int\n" + body}}
	}
	cases := []gapCase{
		{"recover sets a named result", dd1("func Do(cur realm) (err string) { defer func() { if r := recover(); r != nil { err = \"recovered\" } }(); panic(\"x\") }\n"), `ok: ("recovered" string)`},
		{"local counter", dd1("func Do(cur realm) (k int) { defer func() { k += 7 }(); return 1 }\n"), "ok: (8 int)"},
		{"realm guard cleared", dd1("func guarded(cur realm) { busy = true; defer func() { busy = false }(); n++ }\nfunc Do(cur realm) bool { guarded(cur); return busy || n != 1 }\n"), "ok: (false bool)"},
		{"called in place", dd1("func Do(cur realm) int { func() { n = 4 }(); return n }\n"), "ok: (4 int)"},
		{"through a mut parameter of a helper", dd1("type T struct{ F int }\nvar g = &T{}\nfunc set(p mut *T) { defer func() { p.F = 3 }() }\nfunc Do(cur realm) int { set(g); return g.F }\n"), "ok: (3 int)"},
		{"read-only function reached from another realm writes a local", []icbPkg{
			{"gno.land/r/demo/dd1", "0.10", "func Peek() (k int) { defer func() { k = 5 }(); return 1 }\n"},
			{"gno.land/r/demo/dd2", "0.10", "import \"gno.land/r/demo/dd1\"\nfunc Do(cur realm) int { return dd1.Peek() }\n"},
		}, "ok: (5 int)"},
		{"read-only function cannot write its realm", dd1("func Peek() int { defer func() { n = 1 }(); return n }\n"), "cannot mutate package global n"},
		{"deferred literal capturing a scoped callback", dd1("func each(cb scoped func()) { defer func() { cb() }() }\nfunc Do(cur realm) int { each(func() { n++ }); return n }\n"), escape},
		{"deferred literal capturing cur", dd1("func unbusy(cur realm) { busy = false }\nfunc Do(cur realm) int { defer func() { unbusy(cur) }(); return 1 }\n"), escape},
		{"deferred literal storing a scoped callback", dd1("var keep func()\nfunc each(cb scoped func()) { defer func() { keep = cb }() }\n"), escape},
		{"a literal it stores stays read-only", dd1("var keep func()\nfunc Do(cur realm) int { defer func() { keep = func() { n++ } }(); return 1 }\n"), "cannot mutate package global n"},
		{"deferred crossing literal taking cur", dd1("func Do(cur realm) int { defer func(cur realm) { busy = false }(cur); return 1 }\n"), escape},
		{"deferred scoped argument", dd1("func rev(cb scoped func()) { cb() }\nfunc each(cb scoped func()) { defer rev(func() { cb() }) }\n"), escape},
	}
	runGapCases(t, cases)
}

// An exported non-crossing method of an unexported realm type may take a mut
// receiver (sort.Interface's Swap, io.Writer's Write): another realm reaching
// it runs it read-only, as does a call through a plain interface holding it.
func TestInterrealmV3UnexportedMutRecv(t *testing.T) {
	const buf = "type buf struct{ n int }\nfunc (b mut *buf) Write(p []byte) (int, error) { b.n += len(p); return len(p), nil }\n"
	const byN = "type byN []int\nfunc (s byN) Len() int { return len(s) }\nfunc (s mut byN) Swap(i, j int) { s[i], s[j] = s[j], s[i] }\n"
	const writer = "type Writer interface{ Write(p []byte) (int, error) }\n"
	vic := func(body string) icbPkg { return icbPkg{"gno.land/r/demo/vic", "0.10", body} }
	att := func(ver string) icbPkg {
		return icbPkg{"gno.land/r/demo/att", ver, "import \"gno.land/r/demo/vic\"\nfunc Do(cur realm) int { vic.W().Write([]byte(\"abc\")); return vic.N() }\n"}
	}
	cases := []gapCase{
		{"pointer receiver", []icbPkg{vic(buf + "var g = &buf{}\nfunc Do(cur realm) int { g.Write([]byte(\"ab\")); return g.n }\n")}, "ok: (2 int)"},
		{"through a mut interface", []icbPkg{vic(writer + buf + "var g = &buf{}\nfunc Do(cur realm) int { var w mut Writer = g; w.Write([]byte(\"ab\")); return g.n }\n")}, "ok: (2 int)"},
		{"slice receiver", []icbPkg{vic(byN + "var g = []int{1, 2}\nfunc Do(cur realm) int { byN(g).Swap(0, 1); return g[0] }\n")}, "ok: (2 int)"},
		{"exported type stays refused", []icbPkg{vic("type Buf struct{ n int }\nfunc (b mut *Buf) Write(p []byte) (int, error) { return 0, nil }\n")}, "cannot have mut receiver"},
		{"crossing method stays refused", []icbPkg{vic("type tag int\nfunc (t mut *tag) Set(cur realm, v int) { *t = tag(v) }\n")}, "can have a mut receiver only when"},
		{"plain interface call runs read-only", []icbPkg{vic(writer + buf + "var g = &buf{}\nfunc W() Writer { return g }\nfunc N() int { return g.n }\n"), att("0.10")}, "entered without crossing and is read-only"},
		{"another realm cannot call it", []icbPkg{vic(buf + "var g = &buf{}\nfunc W() *buf { return g }\nfunc N() int { return g.n }\n"), att("0.10")}, "cannot mutate read-only reference"},
		{"0.9 realm runs it read-only", []icbPkg{vic(buf + "var g = &buf{}\nfunc W() *buf { return g }\nfunc N() int { return g.n }\n"), att("0.9")}, "entered without crossing and is read-only"},
	}
	runGapCases(t, cases)
}

// `mut I` narrows to any plain interface it satisfies, and a read-only view
// of it may call a method a plain interface could declare. A mut-receiver
// method reached through a plain interface runs read-only.
func TestInterrealmV3MutIfaceNarrow(t *testing.T) {
	const roWrite = "cannot mutate read-only reference"
	lib := icbPkg{"gno.land/p/demo/lib", "0.10", `type T struct{ n int }
func (t mut *T) Inc() { t.n++ }
func (t *T) Size() int { return t.n }
func (t mut *T) Put(v mut any) {}
func (t mut *T) Self() mut *T { return t }
func New() mut *T { return &T{} }
type Tree interface{ Inc(); Size() int; Put(v mut any); Self() mut *T }
`}
	vic := func(body string) icbPkg {
		return icbPkg{"gno.land/r/demo/vic", "0.10", "import \"gno.land/p/demo/lib\"\ntype Sizer interface{ Size() int }\ntype Incer interface{ Inc() }\nvar tree mut lib.Tree = lib.New()\nfunc N() int { return tree.Size() }\n" + body}
	}
	att := func(body string) icbPkg {
		return icbPkg{"gno.land/r/demo/att", "0.10", "import \"gno.land/r/demo/vic\"\n" + body}
	}
	cases := []gapCase{
		{"narrowed to a plain interface", []icbPkg{lib, vic("func Do(cur realm) int { tree.Inc(); var s Sizer = tree; return s.Size() }\n")}, "ok: (1 int)"},
		{"read-only view calls a method", []icbPkg{lib, vic(""), att("func Do(cur realm) int { return vic.N() }\n")}, "ok: (0 int)"},
		{"plain to mut stays refused", []icbPkg{lib, vic("func Do(cur realm) int { var s Incer = tree; var m mut Incer = s; m.Inc(); return 1 }\n")}, "cannot pass or assign read-only value"},
		{"a mut data parameter is callable on a read-only view", []icbPkg{lib, vic("func Peek() { tree.Put(nil) }\n")}, "ok: deployed"},
		{"its mut receiver still runs read-only", []icbPkg{lib, vic("func Peek() { tree.Inc() }\n"), att("func Do(cur realm) int { vic.Peek(); return 0 }\n")}, "read-only"},
		{"a mut result needs mut I", []icbPkg{lib, vic("func Peek() int { return tree.Self().Size() }\n")}, roWrite},
		{"method value of a read-only view stays refused", []icbPkg{lib, vic("func Peek() int { f := tree.Size; return f() }\n")}, roWrite},
		{"through mut I it writes", []icbPkg{lib, vic("func Do(cur realm) int { var m mut Incer = tree; m.Inc(); return N() }\n")}, "ok: (1 int)"},
		{"through the narrowed interface it writes nothing", []icbPkg{lib, vic("func Do(cur realm) int { var p Incer = tree; p.Inc(); return N() }\n")}, "run: method Inc was called through plain interface gno.land/r/demo/vic.Incer"},
		{"from a read-only function", []icbPkg{lib, vic("func Peek() int { tree.Inc(); return N() }\n"), att("func Do(cur realm) int { return vic.Peek() }\n")}, "run: gno.land/r/demo/vic's code was entered without crossing and is read-only"},
		{"a realm's own state handed back", []icbPkg{lib, vic("func Get(cur realm) Incer { return tree }\nfunc Process(cur realm, x Incer) { x.Inc() }\n"),
			att("func Do(cur realm) int { vic.Process(cross(cur), vic.Get(cross(cur))); return vic.N() }\n")}, "run: method Inc was called through plain interface gno.land/r/demo/vic.Incer"},
		{"a realm type's own method", []icbPkg{{"gno.land/r/demo/vic", "0.10", "type Incer interface{ Inc() }\ntype ctr struct{ n int }\nfunc (c mut *ctr) Inc() { c.n++ }\nvar g = &ctr{}\nfunc Get(cur realm) Incer { var m mut Incer = g; return m }\nfunc Process(cur realm, x Incer) { x.Inc() }\nfunc N() int { return g.n }\n"},
			att("func Do(cur realm) int { vic.Process(cross(cur), vic.Get(cross(cur))); return vic.N() }\n")}, "run: method Inc was called through plain interface gno.land/r/demo/vic.Incer"},
	}
	runGapCases(t, cases)
}

// `mut` qualifies only a pointer, slice, map or interface type.
func TestInterrealmV3MutOnValueType(t *testing.T) {
	const notType = "is not a type: mut applies only to a pointer, slice, map or interface type"
	app := func(src string) []icbPkg { return []icbPkg{{"gno.land/r/demo/vic", "0.10", src}} }
	runGapCases(t, []gapCase{
		{"mut int parameter", app("func F(x mut int) int { return x }\nfunc Do(cur realm) int { return F(1) }\n"), "mut int " + notType},
		{"mut named int", app("type N int\nvar n mut N\nfunc Do(cur realm) int { return 1 }\n"), notType},
		{"mut struct field", app("type T struct{ F int }\ntype W struct{ t mut T }\nfunc Do(cur realm) int { return 1 }\n"), notType},
		{"mut array", app("type A [2]*int\nfunc Do(cur realm) int { var a mut A; return len(a) }\n"), notType},
		{"mut named pointer is fine", app("type T struct{ F int }\ntype P *T\nfunc Do(cur realm) int { var p mut P = &T{}; p.F = 2; return p.F }\n"), "ok: (2 int)"},
		{"mut named interface is fine", app("type I interface{ M() }\nfunc Do(cur realm) int { var i mut I; if i == nil { return 1 }; return 0 }\n"), "ok: (1 int)"},
	})
}

// An embedded `mut I` field is named I and keeps its mark.
func TestInterrealmV3EmbedMutIface(t *testing.T) {
	const hdr = "type Mutator interface{ Mutate() }\ntype c struct{ n int }\nfunc (x mut *c) Mutate() { x.n++ }\n"
	app := func(src string) []icbPkg { return []icbPkg{{"gno.land/r/demo/vic", "0.10", hdr + src}} }
	runGapCases(t, []gapCase{
		{"promoted mut method", app("type Wrap struct{ mut Mutator }\nfunc Do(cur realm) int { x := &c{}; w := &Wrap{Mutator: x}; w.Mutate(); w.Mutator.Mutate(); return x.n }\n"), "ok: (2 int)"},
		{"qualified name", []icbPkg{{"gno.land/p/demo/lib", "0.10", "type Mutator interface{ Mutate() }\n"},
			{"gno.land/r/demo/vic", "0.10", "import \"gno.land/p/demo/lib\"\ntype Wrap struct{ mut lib.Mutator }\nfunc Do(cur realm) bool { var w Wrap; return w.Mutator == nil }\n"}}, "ok: (true bool)"},
		{"read-only view writes nothing", app("type Wrap struct{ mut Mutator }\nvar g = &Wrap{Mutator: &c{}}\nfunc poke(w *Wrap) { w.Mutator.Mutate() }\nfunc Do(cur realm) int { poke(g); return 1 }\n"), "run: cannot directly modify readonly tainted object"},
	})
}

// Asserting to a named or alias type of `mut *T` is a mut assertion.
func TestInterrealmV3AssertNamedMut(t *testing.T) {
	const hdr = "type T struct{ F int }\ntype MutPtr mut *T\ntype Alias = mut *T\n"
	app := func(src string) []icbPkg { return []icbPkg{{"gno.land/r/demo/vic", "0.10", hdr + src}} }
	runGapCases(t, []gapCase{
		{"named type writes", app("func Do(cur realm) int { var ma mut any = MutPtr(&T{F: 1}); p := ma.(MutPtr); p.F = 5; return p.F }\n"), "ok: (5 int)"},
		{"named type with ok", app("func Do(cur realm) int { var ma mut any = MutPtr(&T{F: 1}); p, ok := ma.(MutPtr); if !ok { return 0 }; p.F = 5; return p.F }\n"), "ok: (5 int)"},
		{"alias writes", app("func Do(cur realm) int { var ma mut any = &T{F: 1}; p := ma.(Alias); p.F = 5; return p.F }\n"), "ok: (5 int)"},
		{"needs mut any", app("func Do(cur realm) int { var a any = &T{F: 1}; p := a.(Alias); return p.F }\n"), "cannot perform mutable type assertion"},
		{"needs a writable frame", app("func peek(ma mut any) int { p := ma.(MutPtr); return p.F }\nfunc Do(cur realm) int { return 1 }\n"), "in read-only mode"},
	})
}

// `var s []T = nil` is `var s []T`: a local one is mut, a package one is not.
func TestInterrealmV3VarSliceNil(t *testing.T) {
	const roWrite = "cannot mutate read-only reference"
	const roAssign = "cannot pass or assign read-only value"
	app := func(src string) []icbPkg { return []icbPkg{{"gno.land/r/demo/vic", "0.10", src}} }
	runGapCases(t, []gapCase{
		{"local zero", app("func Do(cur realm) int { var s []int; s = append(s, 1); return len(s) }\n"), "ok: (1 int)"},
		{"local nil", app("func Do(cur realm) int { var s []int = nil; s = append(s, 1); return len(s) }\n"), "ok: (1 int)"},
		{"local nil in a read-only function", app("func peek() int { var s []int = nil; s = append(s, 1); s[0] = 3; return s[0] }\nfunc Do(cur realm) int { return peek() }\n"), "ok: (3 int)"},
		{"local nil takes no read-only slice", app("func peek(x []int) { var s []int = nil; s = x; s[0] = 2 }\nfunc Do(cur realm) int { return 1 }\n"), roAssign},
		{"package zero", app("var s []int\nfunc Do(cur realm) int { s = append(s, 1); return len(s) }\n"), roWrite},
		{"package nil", app("var s []int = nil\nfunc Do(cur realm) int { s = append(s, 1); return len(s) }\n"), roWrite},
	})
}
