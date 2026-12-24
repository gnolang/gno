package gnolang

import (
	"strings"
	"testing"
)

// A callback may be lent to a func held in a variable: the call checks the
// function it enters (assertLentParams), since the variable's type names no owner.
func TestInterrealmV3LendThroughValue(t *testing.T) {
	const (
		libP    = "gno.land/p/demo/lib"
		vicP    = "gno.land/r/demo/vic"
		evilP   = "gno.land/r/demo/evil"
		other   = "gno.land/r/demo/evil.%s cannot be lent a callback: it is another realm's function"
		notLent = "cannot be lent a callback: it is gno 0.9 code or declares that parameter without scoped"
		imp     = "import \"" + libP + "\"\n"
		run     = "func Run(cb scoped func(int)) { cb(1) }\nfunc Run2(cb scoped func(int)) { cb(1); cb(1) }\n"
	)
	lib := icbPkg{libP, "0.10", run + `type It interface{ Each(cb scoped func(int)) }
type L struct{}
func (L) Each(cb scoped func(int)) { cb(3) }
func New() It { return L{} }
type Cb scoped func(int)
func Named(cb Cb) { cb(1) }
func Second(_ func(int), cb Cb) { cb(1) }
func Map(f func(int) int) int { return f(2) }
func Count(walk scoped func(yield scoped func(int))) int { c := 0; walk(func(i int) { c += i }); return c }
func Pick(two bool) func(scoped func(int)) { if two { return Run2 }; return Run }
func Via(f func(scoped func(int)), cb scoped func(int)) { f(cb) }
func ApAfter(cb scoped func(int) int, x int) int { return cb(x) }
func ApBefore(x int, cb scoped func(int) int) int { return cb(x) }
func ApVariadic(x int, cbs ...scoped func(int)) { for _, f := range cbs { f(x) } }
func Bump(p mut *int) int { *p += 10; return *p }
`}
	vic := func(body string) icbPkg { return icbPkg{vicP, "0.10", imp + "var n int\nvar _ = lib.Run\n" + body} }
	do := func(body string) icbPkg {
		return vic("func Do(cur realm) int {\n" + body + "\nreturn n }\n")
	}
	// The victim lends its callback to whatever func a caller hands over.
	take := vic("func Take(cur realm, x any) int { x.(func(scoped func(int)))(func(i int) { n += i }); return n }\n" +
		"func TakeVia(cur realm, x any) int { lib.Via(x.(func(scoped func(int))), func(i int) { n += i }); return n }\n")
	evil := func(ver, body string) icbPkg {
		return icbPkg{evilP, ver, imp + "import \"" + vicP + "\"\nvar _ = lib.Run\n" + body}
	}
	own := "type it interface{ each(cb scoped func(int)) }\ntype E struct{}\nfunc (E) each(cb scoped func(int)) { cb(5) }\nvar me it = E{}\n"
	sum := vic("var items = []int{1, 2, 3}\nfunc each(cb scoped func(int)) { for _, v := range items { cb(v) } }\nfunc Sum() int { return lib.Count(func(yield scoped func(int)) { each(yield) }) }\n" + own + "func SumE() int { s := 0; lib.Via(me.each, func(i int) { s += i }); return s }\n")
	for _, tc := range []struct {
		name string
		pkgs []icbPkg
		want string
	}{
		{"picked at run time", []icbPkg{lib, do("run := lib.Pick(true); run(func(i int) { n += i })")}, "ok: (2 int)"},
		{"an interface method held in a local", []icbPkg{lib, do("f := lib.New().Each; f(func(i int) { n += i })")}, "ok: (3 int)"},
		{"a local func by name", []icbPkg{lib, do("add := func(i int) { n += i }; run := lib.Pick(true); run(add)")}, "ok: (2 int)"},
		{"a local func as a named callback type", []icbPkg{lib, do("add := func(i int) { n += i }; lib.Named(add); f := lib.Named; f(add); lib.Named(lib.Cb(add))")}, "ok: (3 int)"},
		{"a literal of a named type calls a local func", []icbPkg{lib, do("add := func(i int) { n += i }; lib.Named(func(i int) { add(i) })")}, "ok: (1 int)"},
		{"a named type that is kept stays read-only", []icbPkg{lib, vic("type F func(int)\nvar kept F\nfunc Do(cur realm) int { add := func(i int) { n += i }; kept = F(add); return n }\n")}, "cannot mutate realm global n"},
		{"a named callback type in second place", []icbPkg{lib, do("add := func(i int) { n += i }; lib.Second(nil, add)")}, "ok: (1 int)"},
		{"a local func handed to a plain parameter still works", []icbPkg{lib, do("get := func(i int) int { return i + 1 }; n = lib.Map(get)")}, "ok: (3 int)"},
		{"a realm function run by another realm lends to its own", []icbPkg{lib,
			vic("func each(cb scoped func(int)) { cb(5) }\nfunc Sum() int { s := 0; each(func(i int) { s += i }); return s }\n"),
			evil("0.10", "func Do(cur realm) int { return vic.Sum() }\n")}, "ok: (5 int)"},
		{"so does one run by gno 0.9 code", []icbPkg{lib,
			vic("func each(cb scoped func(int)) { cb(5) }\nfunc Sum() int { s := 0; each(func(i int) { s += i }); return s }\n"),
			evil("0.9", "func Do(cur realm) int { f := vic.Sum; return f() }\n")}, "ok: (5 int)"},
		{"a method value of a writable object, through any", []icbPkg{lib, vic("type W struct{ v int }\nfunc (w mut *W) each(cb scoped func(int)) { w.v = 7; cb(w.v) }\nvar w mut *W = &W{}\nfunc Do(cur realm) int { var x any = w.each; x.(func(scoped func(int)))(func(i int) { n += i }); return n }\n")}, "cannot escape its lexical call frame"},
		{"a method value of a writable object", []icbPkg{lib, vic("type W struct{ v int }\nfunc (w mut *W) each(cb scoped func(int)) { w.v = 7; cb(w.v) }\nvar w mut *W = &W{}\nfunc Do(cur realm) int { f := w.each; f(func(i int) { n += i }); return n }\n")}, "ok: (7 int)"},
		{"through an embedded object", []icbPkg{lib, vic("type it interface{ mut each(cb scoped func(int)) }\ntype W struct{ v int }\nfunc (w mut *W) each(cb scoped func(int)) { w.v = 7; cb(w.v) }\ntype O struct{ *W }\nvar me it = O{&W{}}\nfunc Do(cur realm) int { f := me.each; f(func(i int) { n += i }); return n }\n")}, "cannot take mut method value each"},
		{"a read-only local func retyped to a plain func type", []icbPkg{lib, vic("type F func(int)\nfunc Do(cur realm) int { add := func(i int) { _ = i }; lib.Run(F(add)); lib.Named(lib.Cb(F(add))); return n }\n")}, "ok: (0 int)"},
		{"a literal retyped to one calls a local func", []icbPkg{lib, vic("type F func(int)\nfunc Do(cur realm) int { add := func(i int) { _ = i }; lib.Run(F(func(i int) { add(i) })); return n }\n")}, "ok: (0 int)"},
		{"a library lends to the literal of a realm read by another", []icbPkg{lib, sum, evil("0.10", "func Do(cur realm) int { return vic.Sum() }\n")}, "ok: (6 int)"},
		{"and of one read by gno 0.9 code", []icbPkg{lib, sum, evil("0.9", "func Do(cur realm) int { f := vic.Sum; return f() }\n")}, "ok: (6 int)"},
		{"and to its method", []icbPkg{lib, sum, evil("0.10", "func Do(cur realm) int { return vic.SumE() }\n")}, "ok: (5 int)"},
		{"a realm read by another is lent no foreign function", []icbPkg{lib,
			vic("func Peek(x any) int { s := 0; lib.Via(x.(func(scoped func(int))), func(i int) { s += i }); return s }\n"),
			evil("0.10", own+"func Do(cur realm) int { return vic.Peek(me.each) }\n")}, "another realm's function"},
		{"held in a map", []icbPkg{lib, do("m := map[string]func(scoped func(int)){\"a\": lib.Run}; m[\"a\"](func(i int) { n += i })")}, "ok: (1 int)"},
		{"in a package variable", []icbPkg{lib, vic("var run = lib.Run\nfunc Do(cur realm) int { run(func(i int) { n += i }); return n }\n")}, "ok: (1 int)"},
		{"this realm's own method", []icbPkg{lib, vic(own + "func Do(cur realm) int { f := me.each; f(func(i int) { n += i }); return n }\n")}, "ok: (5 int)"},
		{"its own method in a package variable", []icbPkg{lib, vic(own + "var f = me.each\nfunc Do(cur realm) int { f(func(i int) { n += i }); return n }\n")}, "ok: (5 int)"},
		{"its own method called by a library", []icbPkg{lib, vic(own + "func Do(cur realm) int { lib.Via(me.each, func(i int) { n += i }); return n }\n")}, "ok: (5 int)"},
		{"its own method writes what it is handed", []icbPkg{lib, vic("type S struct{ v int }\nvar s mut *S = &S{}\ntype it interface{ do(p mut *S, cb scoped func(int)) }\ntype E struct{}\nfunc (E) do(p mut *S, cb scoped func(int)) { p.v = 4; cb(p.v) }\nvar me it = E{}\nfunc Do(cur realm) int { f := me.do; f(s, func(i int) { n += i }); return n + s.v }\n")}, "ok: (8 int)"},
		{"its own method that writes its receiver stays read-only", []icbPkg{lib, vic("type it interface{ mut each(cb scoped func(int)) }\ntype W struct{ v int }\nfunc (w mut *W) each(cb scoped func(int)) { w.v = 7; cb(w.v) }\nvar me it = &W{}\nfunc Do(cur realm) int { f := me.each; f(func(i int) { n += i }); return n }\n")}, "cannot take mut method value each"},
		{"its own function in a package variable", []icbPkg{lib, vic("func own(cb scoped func(int)) { cb(5) }\nvar f = own\nfunc Do(cur realm) int { f(func(i int) { n += i }); return n }\n")}, "ok: (5 int)"},
		{"its own mut-taking function is called by name instead", []icbPkg{lib, vic("func own(p mut *int) { *p = 5 }\nvar f = own\n")}, "call it by name"},
		{"read-only code lends no write", []icbPkg{lib, vic("func Peek() { run := lib.Pick(true); run(func(i int) { n += i }) }\nfunc Do(cur realm) int { Peek(); return n }\n")}, "cannot mutate realm global n"},
		{"a nil func", []icbPkg{lib, do("var run func(scoped func(int)); run(func(i int) { n += i })")}, "nil"},
		{"a caller's library function", []icbPkg{lib, take, evil("0.10", "func Do(cur realm) int { return vic.Take(cross(cur), lib.Run2) }\n")}, "ok: (2 int)"},
		{"another realm's method", []icbPkg{lib, take, evil("0.10", own+"func Do(cur realm) int { return vic.Take(cross(cur), me.each) }\n")}, strings.Replace(other, "%s", "each", 1)},
		{"another realm's method through a library", []icbPkg{lib, take, evil("0.10", own+"func Do(cur realm) int { return vic.TakeVia(cross(cur), me.each) }\n")}, strings.Replace(other, "%s", "each", 1)},
		{"gno 0.9 code", []icbPkg{{libP + "s", "0.10", "type Cb scoped func(int)\ntype F func(Cb)\n"}, lib,
			{vicP, "0.10", "import \"" + libP + "s\"\nvar n int\nfunc Take(cur realm, x any) int { x.(func(libs.Cb))(func(i int) { n += i }); return n }\n"},
			{evilP, "0.9", "import \"" + libP + "s\"\nimport \"" + vicP + "\"\nfunc own(cb libs.Cb) { cb(9) }\nfunc Do(cur realm) int { return vic.Take(cross(cur), own) }\n"}}, notLent},
		// Evaluation-order & sibling side-effect cases (Aion Step 1 analog):
		// Gno evaluates func then args left-to-right without temp-hoisting literals.
		{"sibling side-effect after scoped literal", []icbPkg{lib, do("w := 1\nn = lib.ApAfter(func(x int) int { return w + x }, lib.Bump(&w))")}, "ok: (22 int)"},
		{"sibling side-effect before scoped literal", []icbPkg{lib, do("w := 1\nn = lib.ApBefore(lib.Bump(&w), func(x int) int { return w + x })")}, "ok: (22 int)"},
		{"multi-return forwarding into scoped param", []icbPkg{lib, vic("func pair() (int, func(int) int) { return 3, func(x int) int { return x + 1 } }\nfunc Do(cur realm) int { return lib.ApBefore(pair()) }\n")}, "ok: (4 int)"},
		{"variadic scoped with sibling side-effect", []icbPkg{lib, do("w := 1\nlib.ApVariadic(lib.Bump(&w), func(x int) { n += w + x }, func(x int) { n += x })")}, "ok: (33 int)"},
		{"defer with sibling side-effect and scoped literal", []icbPkg{lib, vic("func Do(cur realm) (res int) {\n\tw := 1\n\tdefer func() { res = n }()\n\tdefer lib.ApAfter(func(x int) int { n += w + x; return n }, lib.Bump(&w))\n\tw = 100\n\treturn 0\n}\n")}, "ok: (111 int)"},
		{"sibling side-effect reassigns callee variable", []icbPkg{lib, vic("func Do(cur realm) int {\n\trun := lib.Pick(false)\n\tswap := func() int { run = lib.Pick(true); return 5 }\n\tvar ap = func(cb scoped func(int), x int) { run(cb); n += x }\n\tap(func(i int) { n += i }, swap())\n\treturn n\n}\n")}, "ok: (7 int)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := icbRun(tc.pkgs...); !strings.Contains(got, tc.want) {
				t.Errorf("got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}
