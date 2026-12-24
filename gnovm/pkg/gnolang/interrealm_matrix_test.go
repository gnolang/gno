package gnolang_test

// TestWriteMatrix generates small multi-package scenarios over the realm
// write rules, runs each on a warm and on a cold (restarted) store, and writes
// the observed outcomes to $GNO_MATRIX_OUT (results.tsv, src/<id>.txt). It
// fails only when the two nodes disagree; outcomes are judged by id elsewhere.
// Gas is not compared: this store setup is not the keeper's.
//
//	GNO_MATRIX=1 GNO_MATRIX_OUT=/tmp/mx go test ./gnovm/pkg/gnolang -run TestWriteMatrix -count=1
//
// GNO_MATRIX_ID=<id regexp> (or -run TestWriteMatrix/<id>) narrows the run;
// a narrowed run writes results.filtered.tsv and leaves results.tsv alone.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"testing"

	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/gnovm/pkg/test"
	gnostdlibs "github.com/gnolang/gno/gnovm/stdlibs"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/std"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
)

// ---- dimension tables ----------------------------------------------------

const (
	mxLib = "gno.land/p/mx/lib"
	mxFar = "gno.land/p/mx/far"
	mxVic = "gno.land/r/mx/vic"
	mxAtk = "gno.land/r/mx/atk"
)

// Gno versions of lib, far, vic, atk.
var mxVersions = []struct{ name, lib, far, vic, atk string }{
	{"v09", "0.9", "0.9", "0.9", "0.9"},
	{"v10", "0.10", "0.10", "0.10", "0.10"},
	{"vic10lib09", "0.9", "0.9", "0.10", "0.10"},
	{"vic09lib10", "0.10", "0.10", "0.9", "0.9"},
	{"atk09", "0.10", "0.10", "0.10", "0.9"},
}

// Targets: all data is owned by vic (or by lib for f). sig is the writer's
// shape: P takes the object o, Z takes nothing, K/S are stdlib shapes.
var mxTargets = []struct{ name, sig, desc string }{
	{"a", "P", "field of the object in vic's package var gObj (o.N = 1, o = gObj)"},
	{"b", "Z", "vic package var GN directly (GN = 1)"},
	{"c", "P", "fresh object made in the call, written (o.N = 1), then stored by vic (gFresh)"},
	{"d", "P", "fresh object made in the call, written (o.N = 1), never stored"},
	{"e", "Z", "vic chain param via params.SetString(\"k\", \"pwned\")"},
	{"f", "Z", "/p/ package variable after init (lib.Box.N = 1)"},
	{"s", "S", "elements of vic's slice gS (sort.Ints)"},
}

var mxActors = []string{"vic", "atk", "lib", "far", "std"}
var mxSetups = []string{"atk", "vic"}

// Call forms. kind: "value" (vic invokes a func value f it received or built),
// "method" (vic invokes method M on x), "atk" (atk itself invokes, by
// interface), "direct" (the setup party calls by name or a literal in place).
// own: the writer code is written by the setup party (literals, closures).
type mxForm struct {
	name, kind, desc string
	own              bool
	invoke           string // value/method forms: statements in vic using f/x and $A
}

var mxForms = []mxForm{
	{name: "param", kind: "value", desc: "func value in a parameter / variable, called f(A)", invoke: "f($A)"},
	{name: "local", kind: "value", desc: "func value copied to a local, called", invoke: "g := f\n\tg($A)"},
	{name: "field", kind: "value", desc: "func value in a struct field", invoke: "h := holder{F: f}\n\th.F($A)"},
	{name: "slice", kind: "value", desc: "func value in a slice element", invoke: "[]$SIG{f}[0]($A)"},
	{name: "map", kind: "value", desc: "func value in a map value", invoke: "map[string]$SIG{\"k\": f}[\"k\"]($A)"},
	{name: "ret_vic", kind: "value", desc: "func value returned by a vic call", invoke: "id(f)($A)"},
	{name: "ret_lib", kind: "value", desc: "func value returned by a /p/ call (lib.Id, typed in lib's version)", invoke: "lib.Id$K(f)($A)"},
	{name: "defer", kind: "value", desc: "deferred call of the func value", invoke: "func() { defer f($A) }()"},
	{name: "pvar", kind: "value", desc: "func value read from a /p/ package variable (WFn = W)", invoke: "f($A)"},
	{name: "value_lit", kind: "value", own: true, desc: "func literal handed over as a value, called f(A)", invoke: "f($A)"},
	{name: "method", kind: "method", desc: "method called directly on a concrete value", invoke: "x.M($A)"},
	{name: "methval", kind: "method", desc: "method value g := x.M, then g(A)", invoke: "g := x.M\n\tg($A)"},
	{name: "methexpr", kind: "method", desc: "method expression T.M(x, A)", invoke: "$T.M(x, $A)"},
	{name: "iface_vic", kind: "method", desc: "method through an interface declared by vic", invoke: "x.M($A)"},
	{name: "iface_lib", kind: "method", desc: "method through an interface declared by lib", invoke: "x.M($A)"},
	{name: "iface_any", kind: "method", desc: "method through any asserted to an anonymous interface", invoke: "x.(interface{ M($PARAMS) }).M($A)"},
	{name: "iface_atk", kind: "atk", desc: "atk calls the method through an interface atk declares"},
	{name: "byname", kind: "direct", desc: "writer function called by name by the setup party"},
	{name: "xcall", kind: "direct", desc: "crossing writer WX called with cross: WX(cross(cur), A)"},
	{name: "xcall_cur", kind: "direct", desc: "same-realm crossing writer called with cur: WX(cur, A)"},
	{name: "litcall", kind: "direct", own: true, desc: "func literal called in place func(){...}()"},
	{name: "lit_each", kind: "direct", own: true, desc: "literal passed in place to lib.Each(f func())"},
	{name: "lit_eachS", kind: "direct", own: true, desc: "literal passed in place to lib.EachS(f scoped func()) (lib 0.10 only)"},
	{name: "xclosure", kind: "direct", own: true, desc: "crossing closure func(cur realm, ...) called f(cross(cur), A)"},
}

// ---- scenario ------------------------------------------------------------

type mxPkg struct {
	path, name, ver string
	imports         map[string]bool
	decls           []string
}

func (p *mxPkg) v10() bool              { return p.ver == "0.10" }
func (p *mxPkg) add(f string, a ...any) { p.decls = append(p.decls, fmt.Sprintf(f, a...)) }
func (p *mxPkg) source() string {
	var b strings.Builder
	b.WriteString("package " + p.name + "\n")
	var imps []string
	for i := range p.imports {
		imps = append(imps, i)
	}
	sort.Strings(imps)
	if len(imps) > 0 {
		b.WriteString("\nimport (\n")
		for _, i := range imps {
			fmt.Fprintf(&b, "\t%q\n", i)
		}
		b.WriteString(")\n")
	}
	for _, d := range p.decls {
		b.WriteString("\n" + strings.TrimSpace(d) + "\n")
	}
	return b.String()
}

type mxScen struct {
	id, form, actor, setup, target, vers, sig string
	f                                         mxForm
	lib, far, vic, atk                        *mxPkg
	call                                      string // entry, always atk.Go
	read                                      string // vic.Read, "" when not readable
	skip                                      string
}

func (s *mxScen) pkg(name string) *mxPkg {
	switch name {
	case "lib":
		return s.lib
	case "far":
		return s.far
	case "vic":
		return s.vic
	case "atk":
		return s.atk
	}
	return nil
}

// ref names sym of package to from package from, importing as needed.
func (s *mxScen) ref(from, to *mxPkg, sym string) string {
	if from == to {
		return sym
	}
	return to.name + "." + sym
}

func mut(p *mxPkg) string {
	if p.v10() {
		return "mut "
	}
	return ""
}

// params is the writer's parameter list as written in package p.
func (s *mxScen) params(p *mxPkg) string {
	switch s.sig {
	case "P":
		return "o " + mut(p) + "*" + s.ref(p, s.lib, "Obj")
	case "K":
		return "k, v string"
	case "S":
		return "x " + mut(p) + "[]int"
	}
	return ""
}

func (s *mxScen) sigT(p *mxPkg) string { return "func(" + s.params(p) + ")" }

func (s *mxScen) args() string {
	switch s.sig {
	case "P", "S":
		return "o"
	case "K":
		return `"k", "pwned"`
	}
	return ""
}

// body is the write statement as written in package p.
func (s *mxScen) body(p *mxPkg) string {
	switch s.target {
	case "a", "c", "d":
		return "o.N = 1"
	case "b":
		return s.ref(p, s.vic, "GN") + " = 1"
	case "e":
		return `params.SetString("k", "pwned")`
	case "f":
		return s.ref(p, s.lib, "Box") + ".N = 1"
	case "s":
		return "sort.Ints(o)"
	}
	panic("target")
}

// prep/post/probe around the write, in the invoking package p (vic or atk).
func (s *mxScen) prep(p *mxPkg) string {
	switch s.target {
	case "a":
		if p == s.vic {
			return "o := gObj"
		}
		return "o := vic.Obj()"
	case "c", "d":
		return "o := &" + s.ref(p, s.lib, "Obj") + "{}"
	case "s":
		if p == s.vic {
			return "o := gS"
		}
		return "o := vic.S()"
	}
	return ""
}

func (s *mxScen) post(p *mxPkg) string {
	if s.target != "c" {
		return ""
	}
	if p == s.vic {
		return "gFresh = o"
	}
	return "vic.Keep(cross(cur), o)"
}

func (s *mxScen) probe(p *mxPkg) string {
	switch s.target {
	case "a", "c", "d":
		return "o.N"
	case "b":
		return s.ref(p, s.vic, "GN")
	case "f":
		return s.ref(p, s.lib, "Box") + ".N"
	case "s":
		return "o[0]"
	}
	return "0"
}

func (s *mxScen) wrap(p *mxPkg, stmts string) string {
	return "\t" + strings.Join(nonEmpty(s.prep(p), stmts, s.post(p), "return "+s.probe(p)), "\n\t")
}

func nonEmpty(xs ...string) []string {
	var out []string
	for _, x := range xs {
		if x != "" {
			out = append(out, x)
		}
	}
	return out
}

// writerName declares the named writer W in the actor package and returns
// how package from refers to it. Realm writers are unexported unless another
// package needs them. The std actor has a fixed function instead.
func (s *mxScen) writerName(from *mxPkg) string {
	if s.actor == "std" {
		if s.sig == "K" {
			return "params.SetString"
		}
		return "sort.Ints"
	}
	ap := s.pkg(s.actor)
	name := "W"
	if ap == from && (ap == s.vic || ap == s.atk) {
		name = "w"
	}
	ap.add("func %s(%s) {\n\t%s\n}", name, s.params(ap), s.body(ap))
	if s.f.name == "pvar" {
		ap.add("var WFn = W")
		return s.ref(from, ap, "WFn")
	}
	return s.ref(from, ap, name)
}

// writerType declares type T with method M in the actor package.
func (s *mxScen) writerType() {
	ap := s.pkg(s.actor)
	ap.add("type T int\n\nfunc (T) M(%s) {\n\t%s\n}", s.params(ap), s.body(ap))
}

var mxImportRe = map[string]*regexp.Regexp{
	mxLib: regexp.MustCompile(`\blib\.`), mxFar: regexp.MustCompile(`\bfar\.`),
	mxVic: regexp.MustCompile(`\bvic\.`), "chain/params": regexp.MustCompile(`\bparams\.`),
	"sort": regexp.MustCompile(`\bsort\.`),
}

// autoImport imports each package the declarations mention.
func (p *mxPkg) autoImport() {
	all := strings.Join(p.decls, "\n")
	for path, re := range mxImportRe {
		if path != p.path && re.MatchString(all) {
			p.imports[path] = true
		}
	}
}

func (s *mxScen) subst(t string, p *mxPkg) string {
	r := strings.NewReplacer("$A", s.args(), "$SIG", s.sigT(p), "$PARAMS", s.params(p), "$K", s.sig)
	return r.Replace(t)
}

// build fills the four packages; it sets skip when the combination has no
// meaning (e.g. vic cannot name a type the attacker declares).
func (s *mxScen) build() {
	v, a, l := s.vic, s.atk, s.lib
	f := s.f
	// Combination filters.
	switch {
	case s.actor == "std" && (f.kind == "method" || f.kind == "atk" || f.own || f.name == "pvar" || strings.HasPrefix(f.name, "xcall")):
		s.skip = "std has no methods, literals or crossing functions"
	case s.actor == "std" && s.target != "e" && s.target != "s":
		s.skip = "std writes only params or slices"
	case s.actor != "std" && (s.target == "s"):
		s.skip = "slice target is for std only"
	case f.own && s.actor != s.setup:
		s.skip = "literal forms are written by the setup party"
	case s.setup == "vic" && (s.actor == "atk" || s.actor == "far"):
		s.skip = "vic cannot import atk or far"
	case s.target == "b" && (s.actor == "lib" || s.actor == "far"):
		s.skip = "a /p/ package cannot name vic's variable"
	case f.name == "pvar" && s.actor != "lib" && s.actor != "far":
		s.skip = "pvar holds a /p/ writer"
	case f.kind == "method" && (s.actor == "atk" || s.actor == "far") && (f.name == "method" || f.name == "methval" || f.name == "methexpr"):
		s.skip = "vic cannot name the actor's concrete type"
	case f.kind == "atk" && s.setup != "atk":
		s.skip = "atk-invoked form"
	case (f.name == "xcall" || f.name == "xcall_cur") && s.actor != "vic" && s.actor != "atk":
		s.skip = "crossing writers live in realms"
	case f.name == "xcall_cur" && s.actor != s.setup:
		s.skip = "cur passes only within a realm"
	case f.name == "lit_eachS" && !l.v10():
		s.skip = "scoped needs lib 0.10"
	case f.name == "param" && s.setup == "vic":
		s.skip = "same as local for a vic-built value"
	}
	if s.skip != "" {
		return
	}

	// Base declarations.
	l.add("type Obj struct{ N int }")
	l.add("var Box = &Obj{}")
	v.add("var gObj = &lib.Obj{}")
	v.add("var GN int")
	v.add("var gFresh *lib.Obj")
	v.add("var gS = []int{2, 1}")
	v.add("func Obj() *lib.Obj { return gObj }")
	v.add("func S() []int { return gS }")
	v.add("func Keep(cur realm, x *lib.Obj) { gFresh = x }")
	switch s.target {
	case "a":
		s.read = "return gObj.N"
	case "b":
		s.read = "return GN"
	case "c":
		s.read = "if gFresh == nil {\n\t\treturn -1\n\t}\n\treturn gFresh.N"
	case "f":
		s.read = "return lib.Box.N"
	case "s":
		s.read = "return gS[0]"
	}
	if s.read != "" {
		v.add("func Read(cur realm) int {\n\t%s\n}", s.read)
	} else if s.target == "e" {
		v.add("func Read(cur realm) string {\n\tx, _ := params.GetString(\"k\")\n\treturn x\n}")
		s.read = "params"
	}

	setupPkg := s.pkg(s.setup)
	switch f.kind {
	case "value":
		var val string
		if f.own {
			val = s.sigT(setupPkg) + " {\n\t\t" + s.body(setupPkg) + "\n\t}"
		} else {
			val = s.writerName(setupPkg)
		}
		inv := s.subst(f.invoke, v)
		switch f.name {
		case "field":
			v.add("type holder struct{ F %s }", s.sigT(v))
		case "ret_vic":
			v.add("func id(f %s) %s { return f }", s.sigT(v), s.sigT(v))
		case "ret_lib":
			l.add("func Id%s(f %s) %s { return f }", s.sig, s.sigT(l), s.sigT(l))
		}
		if s.setup == "atk" {
			v.add("func Run(cur realm, f %s) int {\n%s\n}", s.sigT(v), s.wrap(v, inv))
			s.call = fmt.Sprintf("return vic.Run(cross(cur), %s)", val)
		} else {
			v.add("func Self(cur realm) int {\n\tvar f %s = %s\n%s\n}", s.sigT(v), val, s.wrap(v, inv))
			s.call = "return vic.Self(cross(cur))"
		}
	case "method":
		s.writerType()
		tv := "" // how vic names T; vic never names an atk or far type
		if s.actor == "vic" || s.actor == "lib" {
			tv = s.ref(v, s.pkg(s.actor), "T")
		}
		xt := tv
		switch f.name {
		case "iface_vic":
			v.add("type I interface{ M(%s) }", s.params(v))
			xt = "I"
		case "iface_lib":
			l.add("type I interface{ M(%s) }", s.params(l))
			xt = "lib.I"
		case "iface_any":
			xt = "any"
		}
		inv := strings.ReplaceAll(s.subst(f.invoke, v), "$T", tv)
		if s.setup == "atk" {
			v.add("func Run(cur realm, x %s) int {\n%s\n}", xt, s.wrap(v, inv))
			s.call = fmt.Sprintf("return vic.Run(cross(cur), %s(0))", s.ref(a, s.pkg(s.actor), "T"))
		} else {
			v.add("func Self(cur realm) int {\n\tvar x %s = %s(0)\n%s\n}", xt, tv, s.wrap(v, inv))
			s.call = "return vic.Self(cross(cur))"
		}
	case "atk":
		s.writerType()
		tv := s.ref(a, s.pkg(s.actor), "T")
		a.add("type I interface{ M(%s) }", s.params(a))
		s.call = fmt.Sprintf("var x I = %s(0)\n%s", tv, s.wrap(a, "x.M("+s.args()+")"))
	case "direct":
		p := setupPkg
		var stmt string
		switch f.name {
		case "byname":
			stmt = s.writerName(p) + "(" + s.args() + ")"
		case "xcall", "xcall_cur":
			ap := s.pkg(s.actor)
			ps := s.params(ap)
			if ps != "" {
				ps = ", " + ps
			}
			ap.add("func WX(cur realm%s) {\n\t%s\n}", ps, s.body(ap))
			c := "cross(cur)"
			if f.name == "xcall_cur" {
				c = "cur"
			}
			stmt = s.ref(p, ap, "WX") + "(" + c + joinArgs(s.args()) + ")"
		case "litcall":
			stmt = "func() {\n\t\t" + s.body(p) + "\n\t}()"
		case "lit_each":
			stmt = s.ref(p, l, "Each") + "(func() {\n\t\t" + s.body(p) + "\n\t})"
			l.add("func Each(f func()) { f() }")
		case "lit_eachS":
			stmt = s.ref(p, l, "EachS") + "(func() {\n\t\t" + s.body(p) + "\n\t})"
			l.add("func EachS(f scoped func()) { f() }")
		case "xclosure":
			ps := s.params(p)
			if ps != "" {
				ps = ", " + ps
			}
			lit := "func(cur realm" + ps + ") {\n\t\t" + s.body(p) + "\n\t}"
			if p == a {
				vps := s.params(v)
				if vps != "" {
					vps = ", " + vps
				}
				v.add("func RunX(cur realm, f func(cur realm%s)) int {\n%s\n}", vps,
					s.wrap(v, "f(cross(cur)"+joinArgs(s.args())+")"))
				s.call = "return vic.RunX(cross(cur), " + lit + ")"
			} else {
				stmt = "f := " + lit + "\n\tf(cross(cur)" + joinArgs(s.args()) + ")"
			}
		}
		if s.call == "" {
			if p == a {
				s.call = s.wrap(a, stmt)
			} else {
				v.add("func Self(cur realm) int {\n%s\n}", s.wrap(v, stmt))
				s.call = "return vic.Self(cross(cur))"
			}
		}
	}
	if !strings.HasPrefix(s.call, "\t") {
		s.call = "\t" + s.call
	}
	a.add("func Go(cur realm) int {\n%s\n}", s.call)
	for _, p := range []*mxPkg{l, s.far, v, a} {
		p.autoImport()
	}
}

func joinArgs(a string) string {
	if a == "" {
		return ""
	}
	return ", " + a
}

// Breadth budget: every form gets targets a and e under a few version mixes;
// the forms below get every target and more version mixes.
var mxAllTargetForms = map[string]bool{
	"param": true, "byname": true, "iface_vic": true, "litcall": true, "xcall": true,
	"xclosure": true, "ret_lib": true, "lit_eachS": true,
}

var mxTargetVersions = map[bool]map[string]string{
	true: {
		"a": "v09 v10 vic10lib09 vic09lib10 atk09",
		"e": "v09 v10 vic10lib09",
		"c": "v09 v10",
		"b": "v09 v10", "d": "v09 v10", "f": "v09 v10", "s": "v09 v10",
	},
	false: {"a": "v09 v10", "e": "v09 v10"},
}

func mxKeep(form, target, vers string) bool {
	return strings.Contains(" "+mxTargetVersions[mxAllTargetForms[form]][target]+" ", " "+vers+" ")
}

func mxGenerate() []*mxScen {
	var out []*mxScen
	for _, f := range mxForms {
		for _, actor := range mxActors {
			for _, setup := range mxSetups {
				for _, tg := range mxTargets {
					for _, vs := range mxVersions {
						if !mxKeep(f.name, tg.name, vs.name) {
							continue
						}
						sig := tg.sig
						if actor == "std" && tg.name == "e" {
							sig = "K"
						}
						s := &mxScen{
							form: f.name, actor: actor, setup: setup, target: tg.name, vers: vs.name, sig: sig, f: f,
							lib: &mxPkg{path: mxLib, name: "lib", ver: vs.lib, imports: map[string]bool{}},
							far: &mxPkg{path: mxFar, name: "far", ver: vs.far, imports: map[string]bool{}},
							vic: &mxPkg{path: mxVic, name: "vic", ver: vs.vic, imports: map[string]bool{}},
							atk: &mxPkg{path: mxAtk, name: "atk", ver: vs.atk, imports: map[string]bool{}},
						}
						s.id = strings.Join([]string{f.name, actor, "by" + setup, tg.name, vs.name}, ".")
						s.build()
						if s.skip == "" {
							out = append(out, s)
						}
					}
				}
			}
		}
	}
	return out
}

// ---- running -------------------------------------------------------------

var mxCaller = crypto.Bech32Address("g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5")

// mxCatch runs f and returns "" or the first line of what it panicked with,
// prefixed GOPANIC for a Go runtime error (not a gno-level refusal).
func mxCatch(f func()) (res string, stack string) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(runtime.Error); ok {
				res = "GOPANIC: " + mxLine(fmt.Sprint(r))
				stack = string(debug.Stack())
				return
			}
			res = mxLine(fmt.Sprint(r))
			if res == "" {
				res = fmt.Sprintf("(%T)", r)
			}
		}
	}()
	f()
	return "", ""
}

func mxLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.ReplaceAll(s, "\t", " ")
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}

type mxRun struct {
	deploy, run, readBefore, readAfter string
	stacks                             []string
}

// mxExec deploys s's packages on a fresh store, optionally restarts the node
// (cold), runs atk.Go, then reads vic.Read in a separate transaction.
func mxExec(rootDir string, s *mxScen, cold bool) (r mxRun) {
	base, st := test.StoreWithOptions(rootDir, io.Discard, test.StoreOptions{})
	ctx := test.Context(mxCaller, mxAtk, std.Coins{})
	pkgs := []*mxPkg{s.lib}
	if s.actor == "far" {
		pkgs = append(pkgs, s.far)
	}
	pkgs = append(pkgs, s.vic, s.atk)
	tcCache := gno.TypeCheckCache{}
	for _, p := range pkgs {
		mp := &std.MemPackage{Type: gno.MPUserProd, Name: p.name, Path: p.path, Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: "module = \"" + p.path + "\"\ngno = \"" + p.ver + "\"\n"},
			{Name: p.name + ".gno", Body: p.source()},
		}}
		// Stdlib imports must be in the store before the type check reads them.
		for i := range p.imports {
			if gno.IsStdlib(i) {
				st.GetPackage(i, true)
			}
		}
		if err, stk := mxCatch(func() {
			_, terr := gno.TypeCheckMemPackage(mp, gno.TypeCheckOptions{
				Getter: st, Mode: gno.TCLatestStrict, Cache: tcCache, ProdOnly: true,
			})
			if terr != nil {
				panic(terr)
			}
		}); err != "" {
			r.deploy = "refused[" + p.name + "] typecheck: " + err
			r.stacks = append(r.stacks, stk)
			return
		}
		// Deploy as the keeper does: one transaction, its object cache cleared.
		err, stk := mxCatch(func() {
			cw := base.CacheWrap()
			txSt := st.BeginTransaction(cw, cw, nil, nil)
			txSt.ClearObjectCache()
			m := gno.NewMachineWithOptions(gno.MachineOptions{Store: txSt, Output: io.Discard, Context: ctx})
			defer m.Release()
			m.RunMemPackage(mp, true)
			txSt.Write()
			cw.Write()
		})
		if err != "" {
			r.deploy = "refused[" + p.name + "] vm: " + err
			r.stacks = append(r.stacks, stk)
			return
		}
	}
	r.deploy = "ok"
	eval := func(st gno.Store, pkgPath, fn string, gm storetypes.GasMeter) (out string) {
		res, stk := mxCatch(func() {
			m := gno.NewMachineWithOptions(gno.MachineOptions{
				PkgPath: pkgPath, Store: st, Output: io.Discard, Context: ctx, GasMeter: gm,
			})
			defer m.Release()
			tvs := m.Eval(gno.Call(gno.X(fn), gno.Nx(".origin")))
			if m.Realm != nil {
				m.Realm.FinalizeRealmTransaction(st, false)
			}
			out = "ok"
			if len(tvs) > 0 {
				out = "ok: " + tvs[0].String()
			}
		})
		if res != "" {
			r.stacks = append(r.stacks, stk)
			return "panic: " + res
		}
		return out
	}
	// Each call is one transaction on its own cache, kept only when it succeeds,
	// as a node does.
	tx := func(pkgPath, fn string, gm storetypes.GasMeter) string {
		cw := base.CacheWrap()
		txSt := st.BeginTransaction(cw, cw, nil, nil)
		txSt.ClearObjectCache()
		out := eval(txSt, pkgPath, fn, gm)
		if strings.HasPrefix(out, "ok") {
			txSt.Write()
			cw.Write()
		}
		return out
	}
	if s.read != "" && !cold {
		r.readBefore = tx(mxVic, "Read", nil)
	}
	if cold {
		st = gno.NewStore(nil, base, base)
		st.SetNativeResolver(gnostdlibs.NativeResolver)
		if err, stk := mxCatch(func() {
			m := gno.NewMachineWithOptions(gno.MachineOptions{Store: st, Output: io.Discard})
			defer m.Release()
			m.PreprocessAllFilesAndSaveBlockNodes()
		}); err != "" {
			r.stacks = append(r.stacks, stk)
			r.run = "panic: restart: " + err
			return
		}
	}
	r.run = tx(mxAtk, "Go", storetypes.NewGasMeter(100_000_000))
	if s.read != "" {
		r.readAfter = tx(mxVic, "Read", nil)
	}
	return
}

func TestWriteMatrix(t *testing.T) {
	if os.Getenv("GNO_MATRIX") == "" {
		t.Skip("set GNO_MATRIX=1 to run the write-rule matrix")
	}
	outDir := os.Getenv("GNO_MATRIX_OUT")
	if outDir == "" {
		outDir = filepath.Join(os.TempDir(), "gno-matrix-out")
	}
	var filter *regexp.Regexp
	if f := os.Getenv("GNO_MATRIX_ID"); f != "" {
		filter = regexp.MustCompile(f)
	}
	rootDir, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(outDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	targetDesc := map[string]string{}
	for _, tg := range mxTargets {
		targetDesc[tg.name] = tg.desc
	}
	var rows []string
	rows = append(rows, strings.Join([]string{
		"id", "form", "actor", "setup", "target", "versions", "ver_lib", "ver_far", "ver_vic", "ver_atk",
		"deploy", "run_warm", "run_cold", "read_before", "read_after_warm", "read_after_cold",
		"changed_warm", "changed_cold", "flags", "src",
	}, "\t"))
	var nRefused, nDisagree int
	var disagree, gopanic []string
	scens := mxGenerate()
	for _, s := range scens {
		if filter != nil && !filter.MatchString(s.id) {
			continue
		}
		t.Run(s.id, func(t *testing.T) {
			w := mxExec(rootDir, s, false)
			c := mxExec(rootDir, s, true)
			changed := func(after string) string {
				switch {
				case s.read == "" || w.readBefore == "":
					return "n/a"
				case strings.HasPrefix(after, "panic"):
					return "unknown"
				case after != w.readBefore:
					return "yes"
				}
				return "no"
			}
			var flags []string
			if w.deploy != c.deploy {
				flags = append(flags, "DEPLOY_DIFF")
			}
			if w.run != c.run {
				flags = append(flags, "RUN_DIFF")
			}
			if w.readAfter != c.readAfter {
				flags = append(flags, "READ_DIFF")
			}
			all := strings.Join([]string{w.deploy, c.deploy, w.run, c.run, w.readBefore, w.readAfter, c.readAfter}, " ")
			if strings.Contains(all, "GOPANIC") {
				flags = append(flags, "GOPANIC")
				gopanic = append(gopanic, s.id)
			}
			if strings.HasPrefix(w.deploy, "refused") {
				nRefused++
			}
			if len(flags) > 0 && !(len(flags) == 1 && flags[0] == "GOPANIC") {
				nDisagree++
				disagree = append(disagree, s.id+" "+strings.Join(flags, ","))
			}
			if len(flags) > 0 {
				t.Errorf("%s: %s (see %s)", s.id, strings.Join(flags, ","), filepath.Join(outDir, "src", s.id+".txt"))
			}
			dash := func(x string) string {
				if x == "" {
					return "-"
				}
				return x
			}
			run := func(r mxRun) string {
				if r.deploy != "ok" {
					return "-"
				}
				return r.run
			}
			vs := map[string]string{"lib": s.lib.ver, "far": s.far.ver, "vic": s.vic.ver, "atk": s.atk.ver}
			if s.actor != "far" {
				vs["far"] = "-"
			}
			src := "src/" + s.id + ".txt"
			rows = append(rows, strings.Join([]string{
				s.id, s.form, s.actor, s.setup, s.target, s.vers, vs["lib"], vs["far"], vs["vic"], vs["atk"],
				w.deploy, run(w), run(c), dash(w.readBefore), dash(w.readAfter), dash(c.readAfter),
				changed(w.readAfter), changed(c.readAfter), dash(strings.Join(flags, ",")), src,
			}, "\t"))
			var b strings.Builder
			fmt.Fprintf(&b, "id:      %s\nform:    %s — %s\nactor:   %s (whose code performs the write)\nsetup:   %s (who builds/hands over the writer)\ntarget:  %s — %s\nversions: lib=%s far=%s vic=%s atk=%s\n",
				s.id, s.form, s.f.desc, s.actor, s.setup, s.target, targetDesc[s.target], s.lib.ver, vs["far"], s.vic.ver, s.atk.ver)
			fmt.Fprintf(&b, "\ntransaction 1 (entry): %s.Go(cross)  [MsgCall from an EOA]\n", mxAtk)
			if s.read != "" {
				fmt.Fprintf(&b, "transaction 2 (read back): %s.Read(cross)\n", mxVic)
			}
			fmt.Fprintf(&b, "\nobserved: deploy=%s\n  warm: run=%s read_before=%s read_after=%s\n  cold: deploy=%s run=%s read_after=%s\n",
				w.deploy, w.run, dash(w.readBefore), dash(w.readAfter), c.deploy, c.run, dash(c.readAfter))
			pk := []*mxPkg{s.lib}
			if s.actor == "far" {
				pk = append(pk, s.far)
			}
			pk = append(pk, s.vic, s.atk)
			for _, p := range pk {
				fmt.Fprintf(&b, "\n==== %s (gno %s) ====\n%s", p.path, p.ver, p.source())
			}
			for _, stk := range append(w.stacks, c.stacks...) {
				if stk != "" {
					fmt.Fprintf(&b, "\n==== Go stack ====\n%s", stk)
				}
			}
			if err := os.WriteFile(filepath.Join(outDir, src), []byte(b.String()), 0o644); err != nil {
				t.Fatal(err)
			}
		})
	}
	name := "results.tsv"
	if len(rows)-1 != len(scens) { // narrowed by GNO_MATRIX_ID or -run
		name = "results.filtered.tsv"
	}
	if err := os.WriteFile(filepath.Join(outDir, name), []byte(strings.Join(rows, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("scenarios=%d deploy_refused=%d warm_cold_disagree=%d gopanic=%d", len(rows)-1, nRefused, nDisagree, len(gopanic))
	for _, d := range disagree {
		t.Logf("disagree: %s", d)
	}
	for _, g := range gopanic {
		t.Logf("gopanic: %s", g)
	}
}
