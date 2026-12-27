package gnolang

// TestV3TypeFuzz is a combinatorial random-program fuzzer for gno 0.10's type
// system, runtime mut/interface assertions, cross-package interface narrowing,
// crossing interfaces, and dynamic/deferred callback lending.
//
// For every generated multi-package program, it checks three invariants:
//   1. Independent ADR oracle model == Warm VM outcome (deploy refusal, runtime
//      refusal, or allowed return value / state mutation).
//   2. Warm VM == Cold Restart VM (via icbRunWarmAndCold: fresh DB + reboot +
//      PreprocessAllFilesAndSaveBlockNodes).
//   3. Zero silent safety violations (read-only / foreign / plain-func values
//      never mutate protected state or widen to mut func).
//
// Default runs 400 programs (~5s); scale up with GNO_V3FUZZ_N=3000:
//
//	GNO_V3FUZZ_N=3000 GNO_V3FUZZ_SEED=1 go test -v ./pkg/gnolang -run TestV3TypeFuzz -count=1

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

type v3FuzzVerdict string

const (
	vfAllow  v3FuzzVerdict = "allow"  // deploys and runs with ok: (1 int)
	vfReject v3FuzzVerdict = "reject" // ok: (0 int) (e.g. 2-result assert/switch returned false)
	vfDeploy v3FuzzVerdict = "deploy" // refused at deploy time
	vfRun    v3FuzzVerdict = "run"    // deploys, panics at run time
)

func classifyICBResult(got string) v3FuzzVerdict {
	switch {
	case strings.HasPrefix(got, "deploy "):
		return vfDeploy
	case strings.HasPrefix(got, "run: "):
		return vfRun
	case got == "ok: (1 int)":
		return vfAllow
	case got == "ok: (0 int)":
		return vfReject
	default:
		return v3FuzzVerdict("unexpected:" + got)
	}
}

// ---- Family A: Box & Assert / Switch Laundering ----------------------------

type fuzzBoxSrc struct {
	name         string
	expr         string
	needsHelper  string // optional helper func body in evil
	canEnterMut  bool   // whether value can enter `mut any`
	isWriter     bool   // implements Writer{ Write(p []byte) int }
	canEnterMutW bool   // whether value can enter `mut Writer`
	globalOK     bool   // can be initialized in package-level var
	targets      []fuzzBoxTarget
}

type fuzzBoxTarget struct {
	typeExpr string
	isMut    bool
	// expected outcome when extracted from a box that accepted the source:
	//   boxMut == true: from `mut any` / `mut Writer` in RW mode
	//   boxMut == false: from plain `any` / `Writer`
	// If isMut && !boxMut, deploy always refuses (checked in caller).
	// If isMut && roMode, deploy always refuses (checked in caller).
	okWhenMutBox   bool
	okWhenPlainBox bool
}

func fuzzBoxSources() []fuzzBoxSrc {
	return []fuzzBoxSrc{
		{
			name: "freshPtr", expr: "&T{N: 1}", canEnterMut: true, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut *T", true, true, false},
				{"*T", false, true, true},
				{"mut func() int", true, false, false},
			},
		},
		{
			name: "roPtr", expr: "roSaved", canEnterMut: false, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut *T", true, false, false},
				{"*T", false, true, true},
			},
		},
		{
			name: "foreignPtr", expr: "vic.Get()", canEnterMut: false, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut *vic.Inner", true, false, false},
				{"*vic.Inner", false, true, true},
			},
		},
		{
			name: "freshBoxStruct", expr: "Box{P: saved}", canEnterMut: true, globalOK: true,
			targets: []fuzzBoxTarget{
				{"Box", false, true, true},
				{"mut any", true, true, false},
			},
		},
		{
			name: "roProj1Box", expr: "roBox1(roHolder)", canEnterMut: false, globalOK: false,
			needsHelper: "func roBox1(h *Holder) any { return h.B }",
			targets: []fuzzBoxTarget{
				{"Box", false, true, true},
			},
		},
		{
			name: "roProj2BoxToMutAny", expr: "roHolder2.In.B", canEnterMut: false, globalOK: false,
			targets: []fuzzBoxTarget{
				{"Box", false, false, true},
			},
		},
		{
			name: "unnamedROStruct", expr: "struct{ P *T }{P: saved}", canEnterMut: false, globalOK: true,
			targets: []fuzzBoxTarget{
				{"struct{ P mut *T }", false, false, false},
				{"struct{ P *T }", false, true, true},
			},
		},
		{
			name: "unnamedMutStruct", expr: "struct{ P mut *T }{P: saved}", canEnterMut: true, globalOK: true,
			targets: []fuzzBoxTarget{
				{"struct{ P mut *T }", false, true, true}, // matches runtime type; static result is ROProject'd to struct{ P *T }
				{"struct{ P *T }", false, true, true},
			},
		},
		{
			name: "plainFunc", expr: "plainFn", canEnterMut: true, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut func() int", true, false, false},
				{"func() int", false, true, true},
			},
		},
		{
			name: "mutFunc", expr: "makeCounter()", canEnterMut: true, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut func() int", true, true, false},
				{"func() int", false, false, false}, // mut func cannot drop mut via any
			},
		},
		{
			name: "namedMutFunc", expr: "makeNamed()", canEnterMut: true, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut MyF", true, true, false},
				{"MyF", false, false, false}, // mut MyF cannot drop mut via any
			},
		},
		{
			name: "roProj1MutFunc", expr: "roFnH1.F", canEnterMut: false, globalOK: false,
			targets: []fuzzBoxTarget{
				{"mut MyF", true, false, false},
				{"MyF", false, false, false},
			},
		},
		{
			name: "roProj2MutFunc", expr: "roFnH2.In.F", canEnterMut: false, globalOK: false,
			targets: []fuzzBoxTarget{
				{"mut MyF", true, false, false},
				{"MyF", false, false, false},
			},
		},
		{
			name: "writerFunc", expr: "writerFunc(func(p []byte) int { return len(p) })",
			canEnterMut: true, isWriter: true, canEnterMutW: true, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut myiostd.Writer", true, true, false},
				{"myiostd.Writer", false, true, true},
				{"mut writerFunc", true, false, false},
				{"writerFunc", false, true, true},
			},
		},
		{
			name: "plainFuncMutRecv", expr: "plainW",
			canEnterMut: true, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut lib10.Runner", true, false, false},
				{"lib10.Runner", false, true, true},
				{"mut lib10.W", true, false, false},
			},
		},
		{
			name: "mutFuncMutRecv", expr: "lib10.MakeW()",
			canEnterMut: true, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut lib10.Runner", true, true, false},
				{"lib10.Runner", false, true, true},
				{"mut lib10.W", true, true, false},
			},
		},
		{
			name: "old09Func", expr: "old09F", canEnterMut: false, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut lib10.Runner", true, false, false},
				{"lib09.F", false, true, true},
			},
		},
		{
			name: "old09Prim", expr: `lib09.Name("ok")`, canEnterMut: true, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut Stringer", true, true, false},
				{"Stringer", false, true, true},
				{"lib09.Name", false, true, true},
			},
		},
		{
			name: "stdlibDiscard", expr: "myiostd.Discard",
			canEnterMut: true, isWriter: true, canEnterMutW: true, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut myiostd.StringWriter", true, true, false},
				{"myiostd.StringWriter", false, true, true},
			},
		},
		{
			name: "stdlibMutSlice", expr: "myiostd.MutSlice", canEnterMut: false, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut []byte", true, false, false},
				{"[]byte", false, true, true},
			},
		},
		{
			name: "mutSliceOfRO", expr: "[]*T{saved}", canEnterMut: true, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut []mut *T", true, false, false},
				{"mut []*T", true, true, false},
				{"[]*T", false, true, true},
			},
		},
		{
			name: "sliceOfPlainFunc", expr: "[]func() int{plainFn}", canEnterMut: true, globalOK: true,
			targets: []fuzzBoxTarget{
				{"mut []mut func() int", true, false, false},
				{"mut []func() int", true, true, false},
				{"[]func() int", false, true, true},
			},
		},
		{
			name: "unnamedStructPlainFunc", expr: "struct{ F func() int }{F: plainFn}", canEnterMut: true, globalOK: true,
			targets: []fuzzBoxTarget{
				{"struct{ F mut func() int }", false, false, false},
				{"struct{ F func() int }", false, true, true},
			},
		},
	}
}

func genFuzzBoxAssert(r *rand.Rand) (desc string, pkgs []icbPkg, want v3FuzzVerdict) {
	const (
		stdP   = "myiostd"
		lib09P = "gno.land/p/demo/lib09"
		lib10P = "gno.land/p/demo/lib10"
		vicP   = "gno.land/r/demo/vic"
		evilP  = "gno.land/r/demo/evil"
	)
	srcs := fuzzBoxSources()
	src := srcs[r.Intn(len(srcs))]
	tgt := src.targets[r.Intn(len(src.targets))]

	// Pick carrier box type.
	boxMut := r.Intn(2) == 0
	useWriterBox := src.isWriter && r.Intn(2) == 0
	boxType := "any"
	if useWriterBox {
		boxType = "myiostd.Writer"
	}
	if boxMut {
		boxType = "mut " + boxType
	}
	// Global box vs local box (tests Amino save + cold reload).
	useGlobal := src.globalOK && r.Intn(2) == 0
	// Caller mode: RW vs RO helper.
	roMode := r.Intn(3) == 0
	// Extraction form: 0 = 2-result ok assert, 1 = 1-result panic assert, 2 = type switch.
	form := r.Intn(3)
	// Skip forms where Go's own type checker rejects asserting a concrete type on a non-empty interface.
	if useWriterBox && !strings.Contains(tgt.typeExpr, "Writer") && tgt.typeExpr != "writerFunc" && tgt.typeExpr != "mut writerFunc" {
		useWriterBox = false
		boxType = "any"
		if boxMut {
			boxType = "mut any"
		}
	}

	// ---- Independent Oracle Model ----
	boxAccepts := true
	if boxMut {
		if useWriterBox {
			boxAccepts = src.canEnterMutW
		} else {
			boxAccepts = src.canEnterMut
		}
		// Box with valueViewLosesMut on RO-projected Box{P mut *T} also fails even into plain `any`.
	}
	if src.name == "roProj2BoxToMutAny" {
		// ROProject(Box) has value-receiver method? No, Box has no value-receiver method here;
		// into plain any it's allowed, into mut any it's refused by containsROClonedDeclared.
	}
	if src.name == "roProj1Box" {
		// roBox1 returns `any` (already boxed), so assigning to `mut any` fails (`any` -> `mut any`),
		// into plain `any` succeeds.
		boxAccepts = !boxMut
	}
	// In RO mode, local `var box mut any = ...` cannot use a package global `mut` var (global projects RO).
	if !useGlobal && roMode && (src.name == "freshBoxStruct" || src.name == "unnamedMutStruct") {
		// `saved` is a package global of evil; in RO mode `saved` projects read-only, so `Box{P: saved}` fails at deploy!
		boxAccepts = false
	}
	if !useGlobal && roMode && src.name == "roPtr" {
		// roSaved is already read-only; into plain any ok, into mut any refused.
	}
	// If box is a package global `var box mut any = ...`, reading `box` inside RO mode projects it to plain `any`!
	effBoxMut := boxMut
	if useGlobal && roMode {
		effBoxMut = false
	}
	if src.name == "stdlibDiscard" && !useGlobal {
		// myiostd.Discard retains mut even inside RO mode!
	}

	// Evaluate deploy-time refusal vs runtime outcome.
	switch {
	case !boxAccepts:
		want = vfDeploy
	case tgt.isMut && (!effBoxMut || roMode):
		// Mutable type assert / switch requires a mut interface in RW/Poly mode.
		want = vfDeploy
	default:
		ok := tgt.okWhenPlainBox
		if effBoxMut {
			ok = tgt.okWhenMutBox
		}
		// Special case: plainBox holding `roProj1MutFunc` / `roProj2MutFunc` actually holds runtime `mut MyF`,
		// which refuses `.(MyF)` (cannot drop mut on func!).
		if ok {
			want = vfAllow
		} else if form == 1 {
			want = vfRun
		} else {
			want = vfReject
		}
	}

	// Build extraction code (actually executes / mutates extracted value when allowed!).
	var extract string
	action := ""
	switch tgt.typeExpr {
	case "mut *T":
		action = "v.N++; if v.N >= 2 { return 1 }; return 0"
	case "mut func() int", "mut MyF":
		action = "if v() >= 1 { return 1 }; return 0"
	case "mut lib10.Runner":
		action = "if v.Run() >= 1 { return 1 }; return 0"
	case "mut myiostd.Writer":
		action = `if v.Write([]byte("x")) == 1 { return 1 }; return 0`
	case "mut myiostd.StringWriter":
		action = `if v.WriteString("x") == 1 { return 1 }; return 0`
	case "mut Stringer":
		action = `if v.String() == "ok" { return 1 }; return 0`
	default:
		action = "_ = v; return 1"
	}
	switch form {
	case 0:
		extract = fmt.Sprintf("if v, ok := box.(%s); ok { %s }\n\treturn 0", tgt.typeExpr, action)
	case 1:
		extract = fmt.Sprintf("v := box.(%s)\n\t%s", tgt.typeExpr, action)
	case 2:
		extract = fmt.Sprintf("switch v := box.(type) {\n\tcase %s:\n\t\t%s\n\t}\n\treturn 0", tgt.typeExpr, action)
	}

	var globalDecl, localDecl string
	if useGlobal {
		globalDecl = fmt.Sprintf("var box %s = %s", boxType, src.expr)
	} else {
		localDecl = fmt.Sprintf("\tvar box %s = %s\n", boxType, src.expr)
	}

	var doBody string
	if roMode {
		doBody = fmt.Sprintf("func roRun() int {\n%s\t%s\n}\nfunc Do(cur realm) int { return roRun() }", localDecl, extract)
	} else {
		doBody = fmt.Sprintf("func Do(cur realm) int {\n%s\t%s\n}", localDecl, extract)
	}

	pkgs = []icbPkg{
		{stdP, "0.10", `
type Writer interface { mut Write(p []byte) int }
type StringWriter interface { mut WriteString(s string) int }
type discard struct{}
func (discard) Write(p []byte) int        { return len(p) }
func (discard) WriteString(s string) int  { return len(s) }
var Discard mut Writer = discard{}
var MutSlice mut []byte = []byte{1, 2}
`},
		{lib09P, "0.9", `
type F func() int
func (f F) Run() int { return f() }
type Name string
func (n Name) String() string { return string(n) }
`},
		{lib10P, "0.10", `
type Runner interface { mut Run() int }
type W func() int
func (w mut W) Run() int { return w() }
func MakeW() mut W {
	c := 0
	return func() int { c++; return c }
}
`},
		{vicP, "0.10", `
type Inner struct{ N int }
var saved = &Inner{N: 1}
func Get() *Inner { return saved }
`},
		{evilP, "0.10", fmt.Sprintf(`
import (
	"%s"
	"%s"
	"%s"
	"%s"
)
type T struct{ N int }
var saved = &T{N: 1}
var roSaved *T = saved
type Box struct{ P mut *T }
type Holder struct{ B Box }
type Holder2 struct{ In *Holder }
var roHolder *Holder = &Holder{B: Box{P: saved}}
var roHolder2 *Holder2 = &Holder2{In: roHolder}
type MyF func() int
type FnH1 struct{ F mut MyF }
type FnH2 struct{ In *FnH1 }
var roFnH1 *FnH1 = &FnH1{F: makeNamed()}
var roFnH2 *FnH2 = &FnH2{In: roFnH1}
type writerFunc func(p []byte) int
func (f writerFunc) Write(p []byte) int { return f(p) }
type Stringer interface { String() string }
var plainFn func() int = func() int { return 1 }
var plainW lib10.W = func() int { return 2 }
var old09F lib09.F = func() int { return 3 }
func makeCounter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func makeNamed() mut MyF {
	c := 0
	return func() int { c++; return c }
}
%s
%s
%s
`, stdP, lib09P, lib10P, vicP, src.needsHelper, globalDecl, doBody)},
	}

	desc = fmt.Sprintf("box_assert(src=%s box=%q global=%v ro=%v tgt=%q form=%d)", src.name, boxType, useGlobal, roMode, tgt.typeExpr, form)
	return desc, pkgs, want
}

// ---- Family B: Cross-Package & Embedded Interface Compatibility ------------

type fuzzIfaceShape struct {
	name          string
	actSig        string // method signature on actual (in lib or evil), using $T for T type
	expSig        string // method signature on expected (in evil), using $T for T type
	implBody      string // concrete body for *S
	needsMutIface bool   // actual method cannot appear on plain interface (e.g. returns mut)
	expNeedsMut   bool   // expected method cannot appear on plain interface
	compatIface   bool   // whether actual interface method is compatible with expected interface method
	compatConc    bool   // whether concrete *S satisfies expected interface (given expMut)
}

func fuzzIfaceShapes() []fuzzIfaceShape {
	return []fuzzIfaceShape{
		{
			name: "param_mut_to_ro", actSig: "M(p mut *$T)", expSig: "M(p *$T)",
			implBody: "p.N++", compatIface: false, compatConc: false,
		},
		{
			name: "param_ro_to_mut", actSig: "M(p *$T)", expSig: "M(p mut *$T)",
			implBody: "_ = p.N", compatIface: true, compatConc: true,
		},
		{
			name: "param_mut_to_mut", actSig: "M(p mut *$T)", expSig: "M(p mut *$T)",
			implBody: "p.N++", compatIface: true, compatConc: true,
		},
		{
			name: "param_ro_to_ro", actSig: "M(p *$T)", expSig: "M(p *$T)",
			implBody: "_ = p.N", compatIface: true, compatConc: true,
		},
		{
			name: "ret_mutptr_to_roptr", actSig: "M() mut *$T", expSig: "M() *$T",
			implBody: "return &$T{N: 1}", needsMutIface: true, compatIface: true, compatConc: true,
		},
		{
			name: "ret_roptr_to_mutptr", actSig: "M() *$T", expSig: "M() mut *$T",
			implBody: "return &$T{N: 1}", expNeedsMut: true, compatIface: false, compatConc: false,
		},
		{
			name: "ret_mutfunc_to_plain", actSig: "M() mut func() int", expSig: "M() func() int",
			implBody: "c := 0; return func() int { c++; return c }", needsMutIface: true, compatIface: false, compatConc: false,
		},
		{
			name: "ret_struct_mutfunc_to_plain", actSig: "M() struct{ F mut func() int }", expSig: "M() struct{ F func() int }",
			implBody: "c := 0; return struct{ F mut func() int }{F: func() int { c++; return c }}", needsMutIface: true, compatIface: false, compatConc: false,
		},
		{
			name: "ret_slice_mutfunc_to_plain", actSig: "M() []mut func() int", expSig: "M() []func() int",
			implBody: "c := 0; return []mut func() int{func() int { c++; return c }}", needsMutIface: true, compatIface: false, compatConc: false,
		},
		{
			name: "ret_ptrstruct_mutfunc_to_plain", actSig: "M() *struct{ F mut func() int }", expSig: "M() *struct{ F func() int }",
			implBody: "c := 0; return &struct{ F mut func() int }{F: func() int { c++; return c }}", needsMutIface: true, compatIface: false, compatConc: false,
		},
		{
			name: "ret_map_mutfunc_to_plain", actSig: "M() map[string]mut func() int", expSig: "M() map[string]func() int",
			implBody: `c := 0; return map[string]mut func() int{"k": func() int { c++; return c }}`, needsMutIface: true, compatIface: false, compatConc: false,
		},
		{
			name: "ret_func_mutfunc_to_plain", actSig: "M() func() mut func() int", expSig: "M() func() func() int",
			implBody: "return func() mut func() int { c := 0; return func() int { c++; return c } }", needsMutIface: true, compatIface: false, compatConc: false,
		},
		{
			name: "param_func_mutfunc_to_plain", actSig: "M(cb func(mut func() int))", expSig: "M(cb func(func() int))",
			implBody: "", needsMutIface: true, compatIface: false, compatConc: false,
		},
		{
			name: "ret_iface_mutfunc_to_plain", actSig: "M() mut interface{ K() mut func() int }", expSig: "M() interface{ K() func() int }",
			implBody: "return nil", needsMutIface: true, compatIface: false, compatConc: false,
		},
	}
}

func genFuzzIfaceCompat(r *rand.Rand) (desc string, pkgs []icbPkg, want v3FuzzVerdict) {
	const (
		libP  = "gno.land/p/demo/ilib"
		evilP = "gno.land/r/demo/evil"
	)
	shapes := fuzzIfaceShapes()
	sh := shapes[r.Intn(len(shapes))]
	crossPkg := r.Intn(2) == 0
	embedAct := r.Intn(2) == 0
	embedExp := r.Intn(2) == 0
	fromIface := r.Intn(2) == 0 // interface->interface vs concrete->interface
	actMut := sh.needsMutIface || r.Intn(2) == 0
	expMut := sh.expNeedsMut || r.Intn(2) == 0

	// In realm evilP, concrete exported methods cannot have mut params/results (Law B1),
	// so keep concrete S in libP when crossPkg or when mut appears in signature.
	if !fromIface {
		crossPkg = true
	}

	actT := "T"
	expT := "T"
	if crossPkg {
		expT = "ilib.T"
	}
	actSig := strings.ReplaceAll(sh.actSig, "$T", actT)
	expSig := strings.ReplaceAll(sh.expSig, "$T", expT)
	implBody := strings.ReplaceAll(sh.implBody, "$T", actT)

	// Oracle verdict:
	ok := true
	if fromIface {
		if expMut && !actMut {
			ok = false
		}
		if !sh.compatIface {
			ok = false
		}
	} else {
		if !sh.compatConc {
			ok = false
		}
	}
	if ok {
		want = vfAllow
	} else {
		want = vfDeploy
	}

	// Build interface declarations with optional embedding.
	var actIfaceDecl string
	if embedAct {
		actIfaceDecl = fmt.Sprintf("type InnerAct interface{ %s }\ntype ActI interface{ InnerAct }", actSig)
	} else {
		actIfaceDecl = fmt.Sprintf("type ActI interface{ %s }", actSig)
	}
	var expIfaceDecl string
	if embedExp {
		expIfaceDecl = fmt.Sprintf("type InnerExp interface{ %s }\ntype ExpI interface{ InnerExp }", expSig)
	} else {
		expIfaceDecl = fmt.Sprintf("type ExpI interface{ %s }", expSig)
	}

	actQual := ""
	if actMut {
		actQual = "mut "
	}
	expQual := ""
	if expMut {
		expQual = "mut "
	}

	if crossPkg {
		var useLine string
		if fromIface {
			useLine = fmt.Sprintf("func check(a %silib.ActI) %sExpI { return a }\nfunc Do(cur realm) int { _ = check(nil); return 1 }", actQual, expQual)
		} else {
			useLine = fmt.Sprintf("func Do(cur realm) int { var e %sExpI = ilib.NewS(); _ = e; return 1 }", expQual)
		}
		pkgs = []icbPkg{
			{libP, "0.10", fmt.Sprintf(`
type T struct{ N int }
%s
type S struct{}
func NewS() mut *S { return &S{} }
func (s *S) %s { %s }
`, actIfaceDecl, actSig, implBody)},
			{evilP, "0.10", fmt.Sprintf(`
import "%s"
%s
%s
`, libP, expIfaceDecl, useLine)},
		}
	} else {
		// Same-package interface-to-interface (also tests unexported method half of originPkg when unexported!).
		unexported := r.Intn(2) == 0
		if unexported {
			actIfaceDecl = strings.ReplaceAll(actIfaceDecl, "M(", "m(")
			expIfaceDecl = strings.ReplaceAll(expIfaceDecl, "M(", "m(")
		}
		pkgs = []icbPkg{
			{evilP, "0.10", fmt.Sprintf(`
type T struct{ N int }
%s
%s
func check(a %sActI) %sExpI { return a }
func Do(cur realm) int { _ = check(nil); return 1 }
`, actIfaceDecl, expIfaceDecl, actQual, expQual)},
		}
	}

	desc = fmt.Sprintf("iface_compat(sh=%s cross=%v fromIface=%v embedAct=%v embedExp=%v actMut=%v expMut=%v)",
		sh.name, crossPkg, fromIface, embedAct, embedExp, actMut, expMut)
	return desc, pkgs, want
}

// ---- Family C: Crossing Interfaces & Embedded Pointer Paths ----------------

func genFuzzCrossIface(r *rand.Rand) (desc string, pkgs []icbPkg, want v3FuzzVerdict) {
	const (
		vicP  = "gno.land/r/demo/vic"
		evilP = "gno.land/r/demo/evil"
	)
	crossRealm := r.Intn(2) == 0
	// wrap: 0=roPtr, 1=mutPtr (same-realm only), 2=embedRO (*Inner), 3=embedMut (mut *Inner, same-realm only), 4=embedIface (Setter)
	wrap := r.Intn(5)
	if crossRealm && (wrap == 1 || wrap == 3) {
		wrap = 2
	}
	mutIface := r.Intn(2) == 0
	useCross := crossRealm || r.Intn(2) == 0 // cross-realm must call with cross(cur)
	roMode := !useCross && r.Intn(2) == 0    // RO mode has no `cur` to pass, so only test when !roMode; wait: if roMode, cannot pass cur at all

	_ = roMode
	// Oracle model:
	// 1. Entering `mut Setter`:
	//    - roPtr (wrap==0) -> refused at deploy (cannotEnterMutIface)
	//    - embedRO (`&W{ro}`, wrap==2) -> refused at deploy (promoted mut receiver traverses non-mut embedded pointer)
	//    - embedIface (`W{Setter}`, wrap==4) -> allowed at deploy (named struct embedding plain interface, like sort.reverse),
	//      but non-crossing calls through the embedded plain interface are forced read-only at runtime by f.plainEmbed!
	//    - mutPtr (wrap==1) / embedMut (wrap==3) -> allowed!
	// 2. Entering plain `Setter`:
	//    - always allowed at deploy!
	// 3. Calling `x.Set(cross(cur))`:
	//    - crosses into owner's realm -> always succeeds (`ok: (1 int)`)!
	// 4. Calling same-realm non-crossing `x.Set(cur)`:
	//    - through plain `Setter` OR through embedded plain interface (`wrap == 4`) -> read-only -> panics at runtime (`vfRun`)!
	//    - through `mut Setter` with mutPtr or embedMut -> succeeds (`ok: (1 int)`)!
	switch {
	case mutIface && (wrap == 0 || wrap == 2):
		want = vfDeploy
	case !useCross && (!mutIface || wrap == 4):
		want = vfRun
	default:
		want = vfAllow
	}

	ifaceType := "Setter"
	if mutIface {
		ifaceType = "mut Setter"
	}
	callExpr := "x.Set(cur)"
	if useCross {
		callExpr = "x.Set(cross(cur))"
	}

	if crossRealm {
		var wDecl, initExpr string
		switch wrap {
		case 0:
			initExpr = "vic.Get()"
		case 2:
			wDecl = "type W struct{ *vic.Inner }"
			initExpr = "&W{vic.Get()}"
		case 4:
			wDecl = "type W struct{ Setter }"
			initExpr = "W{vic.Get()}"
		}
		pkgs = []icbPkg{
			{vicP, "0.10", `
type Inner struct{ N int }
var saved = &Inner{N: 1}
func Get() *Inner { return saved }
func (p mut *Inner) Set(cur realm) { p.N++ }
`},
			{evilP, "0.10", fmt.Sprintf(`
import "%s"
type Setter interface{ Set(cur realm) }
%s
func Do(cur realm) int {
	var x %s = %s
	%s
	if vic.Get().N == 2 { return 1 }
	return 0
}
`, vicP, wDecl, ifaceType, initExpr, callExpr)},
		}
	} else {
		var wDecl, initExpr string
		switch wrap {
		case 0:
			initExpr = "roSaved"
		case 1:
			initExpr = "saved"
		case 2:
			wDecl = "type W struct{ *Inner }"
			initExpr = "&W{roSaved}"
		case 3:
			wDecl = "type W struct{ mut *Inner }"
			initExpr = "&W{saved}"
		case 4:
			wDecl = "type W struct{ Setter }"
			initExpr = "W{roSaved}"
		}
		pkgs = []icbPkg{
			{evilP, "0.10", fmt.Sprintf(`
type Inner struct{ N int }
var saved = &Inner{N: 1}
var roSaved *Inner = saved
func (p mut *Inner) Set(cur realm) { p.N++ }
type Setter interface{ Set(cur realm) }
%s
func Do(cur realm) int {
	var x %s = %s
	%s
	if saved.N == 2 { return 1 }
	return 0
}
`, wDecl, ifaceType, initExpr, callExpr)},
		}
	}

	desc = fmt.Sprintf("cross_iface(crossRealm=%v wrap=%d mutIface=%v useCross=%v)", crossRealm, wrap, mutIface, useCross)
	return desc, pkgs, want
}

// ---- Family D: Dynamic Var / Defer / Own-Realm Scoped Lending --------------

func genFuzzLendCombos(r *rand.Rand) (desc string, pkgs []icbPkg, want v3FuzzVerdict) {
	const (
		lib09P = "gno.land/p/demo/l09"
		lib10P = "gno.land/p/demo/l10"
		evilP  = "gno.land/r/demo/evil"
	)
	// lender: 0=lib10.EachS, 1=lib10.Pick(), 2=ownEach (var), 3=iface.EachS (var), 4=lib09.Each (direct), 5=lib10.EachWithSide (sibling side-effect)
	lender := r.Intn(6)
	useDefer := r.Intn(2) == 0
	// cb: 0=inline GN++, 1=inferred local add, 2=captures cur, 3=mut-recv method value c.inc, 4=escaped local
	cb := r.Intn(5)
	roMode := r.Intn(3) == 0
	if cb == 2 && roMode {
		roMode = false // RO mode has no `cur`
	}

	// Oracle model:
	switch {
	case lender == 4:
		// 0.9 library cannot be lent a writing callback (or mut-recv method value).
		if cb == 0 || cb == 1 || cb == 2 || cb == 3 || cb == 4 {
			want = vfDeploy
		}
	case cb == 4:
		// Escaped local func cannot write GN.
		want = vfDeploy
	case roMode && (cb == 0 || cb == 1):
		// In RO mode, writing GN is refused at deploy.
		want = vfDeploy
	case useDefer && (cb == 2 || cb == 3):
		// Deferred call cannot hold cur-capturing literal or scoped mut-receiver method value.
		want = vfDeploy
	case roMode && cb == 3:
		// c is a fresh local &C{}, so c.inc writes fresh local even in RO mode!
		want = vfAllow
	default:
		want = vfAllow
	}

	var setup, callStmt string
	switch lender {
	case 0:
		callStmt = "l10.EachS(%s)"
	case 1:
		setup = "\trun := l10.Pick()\n"
		callStmt = "run(%s)"
	case 2:
		setup = "\tf := ownEach\n"
		callStmt = "f(%s)"
	case 3:
		setup = "\tf := l10.DefaultRunner.EachS\n"
		callStmt = "f(%s)"
	case 4:
		callStmt = "l09.Each(%s)"
	case 5:
		setup = "\tsib := 0\n"
		if r.Intn(2) == 0 {
			callStmt = "l10.EachSideAfter(%s, l10.Bump(&sib))"
		} else {
			callStmt = "l10.EachSideBefore(l10.Bump(&sib), %s)"
		}
	}
	if useDefer {
		callStmt = "defer " + callStmt
	}

	var cbSetup, cbArg, checkStmt string
	switch cb {
	case 0:
		cbArg = "func() { GN++ }"
		checkStmt = "if GN == 1 { return 1 }\n\treturn 0"
	case 1:
		cbSetup = "\tadd := func() { GN++ }\n"
		cbArg = "add"
		checkStmt = "if GN == 1 { return 1 }\n\treturn 0"
	case 2:
		cbArg = "func() { _ = cur.Address(); GN++ }"
		checkStmt = "if GN == 1 { return 1 }\n\treturn 0"
	case 3:
		cbSetup = "\tc := &C{}\n"
		cbArg = "c.inc"
		checkStmt = "if c.n == 1 { return 1 }\n\treturn 0"
	case 4:
		cbSetup = "\tadd := func() { GN++ }\n\tsavedFn = add\n"
		cbArg = "add"
		checkStmt = "return 1"
	}
	if useDefer {
		// Deferred call runs on return; inspect via named result!
		if cb == 3 {
			checkStmt = "return 0"
		} else {
			checkStmt = "return 0"
		}
	}

	var runBody string
	if useDefer {
		if cb == 3 {
			runBody = fmt.Sprintf(`func runInner(cur realm) (res int) {
	c := &C{}
	defer func() {
		if c.n == 1 { res = 1 }
	}()
%s	%s
	return 0
}`, setup, fmt.Sprintf(callStmt, cbArg))
		} else {
			runBody = fmt.Sprintf(`func runInner(cur realm) (res int) {
	defer func() {
		if GN == 1 { res = 1 }
	}()
%s%s	%s
	return 0
}`, cbSetup, setup, fmt.Sprintf(callStmt, cbArg))
		}
		if roMode {
			runBody = strings.Replace(runBody, "runInner(cur realm)", "runInner()", 1)
			runBody += "\nfunc Do(cur realm) int { return runInner() }"
		} else {
			runBody += "\nfunc Do(cur realm) int { return runInner(cur) }"
		}
	} else {
		if roMode {
			runBody = fmt.Sprintf("func runInner() int {\n%s%s\t%s\n\t%s\n}\nfunc Do(cur realm) int { return runInner() }",
				cbSetup, setup, fmt.Sprintf(callStmt, cbArg), checkStmt)
		} else {
			runBody = fmt.Sprintf("func Do(cur realm) int {\n%s%s\t%s\n\t%s\n}",
				cbSetup, setup, fmt.Sprintf(callStmt, cbArg), checkStmt)
		}
	}

	pkgs = []icbPkg{
		{lib09P, "0.9", `func Each(f func()) { f() }`},
		{lib10P, "0.10", `
func EachS(f scoped func()) { f() }
func EachSideAfter(f scoped func(), _ int) { f() }
func EachSideBefore(_ int, f scoped func()) { f() }
func Bump(p mut *int) int { *p++; return *p }
func Pick() func(scoped func()) { return EachS }
type IRunner interface{ EachS(f scoped func()) }
type runnerImpl struct{}
func (runnerImpl) EachS(f scoped func()) { f() }
var DefaultRunner IRunner = runnerImpl{}
`},
		{evilP, "0.10", fmt.Sprintf(`
import (
	"%s"
	"%s"
)
var GN int
var savedFn func()
type C struct{ n int }
func (c mut *C) inc() { c.n++ }
func ownEach(f scoped func()) { f() }
%s
`, lib09P, lib10P, runBody)},
	}

	desc = fmt.Sprintf("lend_combos(lender=%d defer=%v cb=%d ro=%v)", lender, useDefer, cb, roMode)
	return desc, pkgs, want
}

// ---- Family E: Multi-Hop & 0.9/0.10 Mixed Laundering Chains ----------------

func genFuzzMultiHop(r *rand.Rand) (desc string, pkgs []icbPkg, want v3FuzzVerdict) {
	const (
		stdP   = "myiostd"
		lib09P = "gno.land/p/demo/m09"
		lib10P = "gno.land/p/demo/m10"
		vicP   = "gno.land/r/demo/vic"
		evilP  = "gno.land/r/demo/evil"
	)
	mode := r.Intn(7)
	useGlobal := r.Intn(2) == 0

	switch mode {
	case 0:
		// 2-hop mut interface assert chain: mut any -> mut Writer -> mut StringWriter (valid for Discard)
		var gDecl, lDecl string
		if useGlobal {
			gDecl = "var a mut any = myiostd.Discard"
		} else {
			lDecl = "\tvar a mut any = myiostd.Discard\n"
		}
		want = vfAllow
		pkgs = []icbPkg{
			{stdP, "0.10", `
type Writer interface { mut Write(p []byte) int }
type StringWriter interface { mut WriteString(s string) int }
type discard struct{}
func (discard) Write(p []byte) int       { return len(p) }
func (discard) WriteString(s string) int { return len(s) }
var Discard mut Writer = discard{}
`},
			{evilP, "0.10", fmt.Sprintf(`
import "%s"
%s
func Do(cur realm) int {
%s	w := a.(mut myiostd.Writer)
	sw := w.(mut myiostd.StringWriter)
	if sw.WriteString("a") == 1 { return 1 }
	return 0
}
`, stdP, gDecl, lDecl)},
		}
		desc = fmt.Sprintf("multi_hop(2hop_discard global=%v)", useGlobal)
	case 1:
		// 2-hop mut interface assert chain on plain func with mut-recv method: mut any -> mut Runner (MUST reject!)
		form := r.Intn(2) // 0=ok, 1=switch
		var gDecl, lDecl string
		if useGlobal {
			gDecl = "var a mut any = plainW"
		} else {
			lDecl = "\tvar a mut any = plainW\n"
		}
		extract := `if r, ok := a.(mut m10.Runner); ok { if r.Run() > 0 { return 1 } }; return 0`
		if form == 1 {
			extract = `switch r := a.(type) { case mut m10.Runner: if r.Run() > 0 { return 1 } }; return 0`
		}
		want = vfReject
		pkgs = []icbPkg{
			{lib10P, "0.10", `
type Runner interface { mut Run() int }
type W func() int
func (w mut W) Run() int { return w() }
`},
			{evilP, "0.10", fmt.Sprintf(`
import "%s"
var plainW m10.W = func() int { return 7 }
%s
func Do(cur realm) int {
%s	%s
}
`, lib10P, gDecl, lDecl, extract)},
		}
		desc = fmt.Sprintf("multi_hop(plainW_mut_runner global=%v form=%d)", useGlobal, form)
	case 2:
		// Plain `any` -> assert/switch to `struct{ P mut *T }` -> attempt to write `v.P.N = 99` (MUST refuse at deploy!)
		useSwitch := r.Intn(2) == 0
		body := `v := a.(struct{ P mut *T }); v.P.N = 99; return 1`
		if useSwitch {
			body = `switch v := a.(type) { case struct{ P mut *T }: v.P.N = 99; return 1 }; return 0`
		}
		want = vfDeploy
		pkgs = []icbPkg{
			{evilP, "0.10", fmt.Sprintf(`
type T struct{ N int }
var saved = &T{N: 1}
func Do(cur realm) int {
	var a any = struct{ P mut *T }{P: saved}
	%s
}
`, body)},
		}
		desc = fmt.Sprintf("multi_hop(plain_any_struct_write switch=%v)", useSwitch)
	case 3:
		// 0.9 bridge: mut func passed through 0.9 `m09.IdAny(x any) any` -> cannot drop mut via `.(func() int)`!
		var gDecl, lDecl string
		if useGlobal {
			gDecl = "var box any = m09.IdAny(makeCounter())"
		} else {
			lDecl = "\tvar box any = m09.IdAny(makeCounter())\n"
		}
		want = vfReject
		pkgs = []icbPkg{
			{lib09P, "0.9", `func IdAny(x any) any { return x }`},
			{evilP, "0.10", fmt.Sprintf(`
import "%s"
func makeCounter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
%s
func Do(cur realm) int {
%s	if _, ok := box.(func() int); ok { return 1 }
	return 0
}
`, lib09P, gDecl, lDecl)},
		}
		desc = fmt.Sprintf("multi_hop(09_idany_mutfunc_drop global=%v)", useGlobal)
	case 4:
		// 0.9 bridge: mut func passed through 0.9 `m09.CallAny(x any)` -> erased mut func runs read-only and panics on c++!
		want = vfRun
		pkgs = []icbPkg{
			{lib09P, "0.9", `func CallAny(x any) int { return x.(func() int)() }`},
			{evilP, "0.10", fmt.Sprintf(`
import "%s"
func makeCounter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
var fn mut func() int = makeCounter()
func Do(cur realm) int {
	if m09.CallAny(fn) > 0 { return 1 }
	return 0
}
`, lib09P)},
		}
		desc = "multi_hop(09_callany_erased_mutfunc)"
	case 5:
		// Cross-package unexported same-name method: m10.Sealed{ m() mut func() int } vs evil.Local{ m() func() int }
		want = vfDeploy
		pkgs = []icbPkg{
			{lib10P, "0.10", `type Sealed interface { m() mut func() int }`},
			{evilP, "0.10", fmt.Sprintf(`
import "%s"
type Local interface { m() func() int }
func bad(a mut m10.Sealed) Local { return a }
func Do(cur realm) int { _ = bad(nil); return 1 }
`, lib10P)},
		}
		desc = "multi_hop(crosspkg_unexported_same_name)"
	case 6:
		// Cross-realm 2-hop: foreign *vic.Inner in plain any -> assert to plain Setter -> cross(cur) (allowed!) vs RO assert to mut Setter (deploy refused!)
		tryMut := r.Intn(2) == 0
		if tryMut {
			want = vfDeploy
		} else {
			want = vfAllow
		}
		tgt := "Setter"
		if tryMut {
			tgt = "mut Setter"
		}
		pkgs = []icbPkg{
			{vicP, "0.10", `
type Inner struct{ N int }
var saved = &Inner{N: 1}
func Get() *Inner { return saved }
func (p mut *Inner) Set(cur realm) { p.N++ }
`},
			{evilP, "0.10", fmt.Sprintf(`
import "%s"
type Setter interface { Set(cur realm) }
func Do(cur realm) int {
	var a any = vic.Get()
	s := a.(%s)
	s.Set(cross(cur))
	if vic.Get().N == 2 { return 1 }
	return 0
}
`, vicP, tgt)},
		}
		desc = fmt.Sprintf("multi_hop(foreign_any_setter tryMut=%v)", tryMut)
	}
	return desc, pkgs, want
}

func TestV3TypeFuzz(t *testing.T) {
	n, seed0 := 500, int64(1)
	if v, err := strconv.Atoi(os.Getenv("GNO_V3FUZZ_N")); err == nil && v > 0 {
		n = v
	}
	if v, err := strconv.ParseInt(os.Getenv("GNO_V3FUZZ_SEED"), 10, 64); err == nil {
		seed0 = v
	}

	counts := map[string]int{}
	verdicts := map[v3FuzzVerdict]int{}
	r := rand.New(rand.NewSource(seed0))

	for i := 0; i < n; i++ {
		var desc string
		var pkgs []icbPkg
		var want v3FuzzVerdict
		fam := i % 5
		switch fam {
		case 0:
			desc, pkgs, want = genFuzzBoxAssert(r)
			counts["box_assert"]++
		case 1:
			desc, pkgs, want = genFuzzIfaceCompat(r)
			counts["iface_compat"]++
		case 2:
			desc, pkgs, want = genFuzzCrossIface(r)
			counts["cross_iface"]++
		case 3:
			desc, pkgs, want = genFuzzLendCombos(r)
			counts["lend_combos"]++
		case 4:
			desc, pkgs, want = genFuzzMultiHop(r)
			counts["multi_hop"]++
		}

		gotRaw := icbRunWarmAndCold(t, pkgs...)
		got := classifyICBResult(gotRaw)
		verdicts[got]++
		if got != want {
			var src strings.Builder
			for _, p := range pkgs {
				fmt.Fprintf(&src, "=== %s (%s) ===\n%s\n", p.path, p.ver, p.body)
			}
			t.Fatalf("seed=%d case #%d %s:\n  oracle want=%s\n  vm     got =%s (%q)\n%s",
				seed0, i, desc, want, got, gotRaw, src.String())
		}
	}
	t.Logf("TestV3TypeFuzz: %d warm==cold programs, 0 disagreements, families=%v verdicts=%v", n, counts, verdicts)
}
