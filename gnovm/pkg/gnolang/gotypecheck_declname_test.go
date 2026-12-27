package gnolang

import (
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/std"
)

// The reserved-name rule belongs to the deploy gate, so every shape it
// refuses must be refused HERE. The companion tests in
// reserved_names_boot_test.go pin the other half: preprocess, which re-runs
// stored packages at node boot, must accept them all.
func TestCheckDeclNames(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"param", "func F(len int) int { return len }", "cannot be shadowed: len"},
		{"result", "func F(f float64) (int float64, frac float64) { return 1, 0.5 }", "cannot be shadowed: int"},
		{"uverse param", "func F(address string) string { return address }", "cannot be shadowed: address"},
		{"receiver", "type T struct{}\nfunc (string T) M() {}", "cannot be shadowed: string"},
		{"range", "func F(xs []int) { for len := range xs { _ = len } }", "cannot be shadowed: len"},
		{"type switch", "func F(a any) { switch len := a.(type) { default: _ = len } }", "cannot be shadowed: len"},
		{"local", "func F() { len := 3; _ = len }", "cannot be shadowed: len"},
		{"package level", "var len = 3", "cannot be shadowed: len"},
		{"func type param", "type S struct{ F func(len int) int }", "cannot be shadowed: len"},
		{"interface method", "type I interface{ M(len int) int }", "cannot be shadowed: len"},
		{"closure param", "func F() { g := func(panic string) {}; _ = g }", "cannot be shadowed: panic"},
		{"local type", "func F() { type len struct{}; _ = len{} }", "cannot be shadowed: len"},
		{"cur local", "func F() { cur := 1; _ = cur }", "contextual keyword"},
		{"cur non-realm param", "func F(cur int) int { return cur }", "contextual keyword"},
		{"cur func", "func cur() {}", "contextual keyword"},
		{"cur second param", "func F(a int, cur realm) {}", "contextual keyword"},
		// An import binds its package name in file scope; without an alias
		// the binding is implicit, and go/types records it in Implicits.
		{"cur implicit import", "import \"gno.land/p/demo/cur\"\n\nfunc F() bool { return cur.Previous().IsUser() }", "contextual keyword"},
		{"builtin implicit import", "import \"gno.land/p/demo/len\"\n\nfunc F() int { return len.N }", "cannot be shadowed: len"},
		// prepareGoGno0p9 strips main's and init's single parameter before
		// go/types runs, so the gate reads the stripped names itself.
		{"main param builtin", "func main(panic func(string)) string { panic(\"x\"); return \"\" }", "cannot be shadowed: panic"},
		{"main param cur int", "func main(cur int) {}", "contextual keyword"},
		{"init param builtin", "func init(len int) {}", "cannot be shadowed: len"},
		{"init param cur int", "func init(cur int) {}", "contextual keyword"},
		{"init param cur second", "func init(x, cur realm) {}", "contextual keyword"},
		{"main param nested func param", "func main(_ func(len int)) {}", "cannot be shadowed: len"},
		{"main param nested func result", "func main(_ func() (len int)) {}", "cannot be shadowed: len"},
		{"main param nested cur int", "func main(_ func(cur int)) {}", "contextual keyword"},
		{"main param nested interface", "func main(_ interface{ M(len int) }) {}", "cannot be shadowed: len"},
		// A bodyless init is refused as in Go; a bodyless main(cur realm)
		// passes like any bodyless func (preprocess wants a native body).
		{"init cur realm no body", "func init(cur realm)", "func init must have a body"},
		{"init no body", "func init()", "func init must have a body"},
		{"main cur realm no body", "func main(cur realm)", ""},
		// `:=` with one new variable ASSIGNS cur, so go/types records it in
		// Uses, not Defs; checkDeclNames alone never sees this shape.
		{"cur same-scope rebind", "func F(cur realm) string { cur, y := cur, 1; _ = y; return cur.PkgPath() }", "cannot reassign the crossing"},
		// The shape preprocess must still accept for stored packages: a local
		// `cur` threaded from a crossing function with a blank first param.
		{"cur threaded from blank param", "func G(cur realm) string { return cur.PkgPath() }\nfunc F(_ realm, c realm) string { cur := c; return G(cur) }", "contextual keyword"},

		// The one legal binding, and the shapes the rule must not touch.
		{"crossing first param", "func F(cur realm) {}", ""},
		{"main cur realm", "func main(cur realm) {}", ""},
		{"init cur realm", "func init(cur realm) {}", ""},
		{"init blank realm", "var N int\n\nfunc init(_ realm) { N = 7 }", ""},
		{"init cur realm alias", "type R = realm\n\nfunc init(cur R) {}", ""},
		{"main blank realm", "func main(_ realm) {}", ""},
		{"main param nested cur realm", "func main(_ func(cur realm)) {}", ""},
		{"main param nested struct field", "func main(_ struct{ len int }) {}", ""},
		{"aliased import", "import l \"gno.land/p/demo/len\"\n\nfunc F() int { return l.N }", ""},
		{"blank", "func F() { _ = 1 }", ""},
		{"ordinary names", "func F(n int) int { return n }", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := typeCheckProbe(probePkg(tc.body))
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("refused a legal binding: %v", err)
			case tc.want != "" && err == nil:
				t.Fatal("accepted")
			case tc.want != "" && !strings.Contains(err.Error(), tc.want):
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

// In a gno 0.10 package `mut` and `scoped` are keywords: whatever the
// scanner leaves of them is a name, refused; in 0.9 they are ordinary names.
func TestCheckDeclNamesV3Qualifiers(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"var", "var mut = 1"},
		{"const", "const scoped = 1"},
		{"local", "func F() { mut := 1; _ = mut }"},
		{"param", "func F(scoped int) int { return scoped }"},
		{"param list", "func F(mut, n int) int { return mut + n }"},
		{"result", "func F() (scoped int) { return 1 }"},
		{"receiver", "type T struct{}\nfunc (scoped T) M() {}"},
		{"range", "func F(xs []int) { for mut := range xs { _ = mut } }"},
		{"type switch", "func F(a any) { switch mut := a.(type) { default: _ = mut } }"},
		{"for init", "func F() { for mut := 0; mut < 1; mut++ {} }"},
		{"func", "func mut() {}"},
		{"type", "type scoped int"},
		{"closure param", "func F() { g := func(scoped string) {}; _ = g }"},
		{"import alias", "import mut \"gno.land/p/demo/len\"\n\nvar _ = mut.N"},
		{"implicit import", "import \"gno.land/p/demo/scoped\"\n\nvar _ = scoped.N"},
		{"main param", "func main(scoped int) {}"},
		{"field", "type S struct{ mut, n int }"},
		{"field scoped", "type S struct{ scoped int }"},
		{"method", "type T struct{}\nfunc (T) scoped() {}"},
		{"interface method", "type I interface{ mut() }"},
		{"label", "func F() {\nmut:\n\tfor {\n\t\tbreak mut\n\t}\n}"},
		{"main param nested field", "func main(_ struct{ scoped int }) {}"},
		{"main param nested method", "func main(_ interface{ mut() }) {}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkQualifierRule(t, probePkgAt(GnoVerLatest, tc.body), probePkgAt(GnoVerInterrealmV3, tc.body))
		})
	}
	// The refusal names the first use in source order, main's stripped
	// parameter included, as checkDeclNames does.
	t.Run("first in source order", func(t *testing.T) {
		err := typeCheckProbe(probePkgAt(GnoVerInterrealmV3, "func main(scoped int) {}\n\nvar mut = 1"))
		if err == nil || !strings.Contains(err.Error(), "a.gno:3:11: `scoped`") {
			t.Fatalf("want main's parameter reported, got %v", err)
		}
	})
	t.Run("package clause", func(t *testing.T) {
		pkgAt := func(gno string) *std.MemPackage {
			mpkg := probePkgAt(gno, "")
			mpkg.Name, mpkg.Path = "mut", "gno.land/r/demo/mut"
			mpkg.Files[0].Body = genGnoMod(mpkg.Path, gno)
			mpkg.Files[1].Body = "package mut\n"
			return mpkg
		}
		checkQualifierRule(t, pkgAt(GnoVerLatest), pkgAt(GnoVerInterrealmV3))
	})
	for _, tc := range []struct{ name, body string }{
		{"mut qualifier", "type T struct{ N int }\nfunc f(p mut *T) { p.N = 1 }"},
		{"scoped qualifier", "func f(cb scoped func()) { cb() }"},
		{"mut variadic", "func f(xs mut ...int) { xs[0] = 1 }"},
		{"mut map any interface", "func f(m mut map[string]int, a mut any, i mut interface{}) {}"},
		{"mut receiver", "type T struct{ N int }\nfunc (p mut *T) M() { p.N = 1 }"},
		{"aliased import of a package named scoped", "import s \"gno.land/p/demo/scoped\"\n\nvar _ = s.N"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := typeCheckProbe(probePkgAt(GnoVerInterrealmV3, tc.body)); err != nil {
				t.Fatalf("0.10 refused a legal shape: %v", err)
			}
		})
	}
}

// -v3-check judges every package as 0.10, names included.
func TestCheckDeclNamesV3CheckFlag(t *testing.T) {
	prev := EnableInterrealmV3Check
	EnableInterrealmV3Check = true
	t.Cleanup(func() { EnableInterrealmV3Check = prev })
	err := typeCheckProbe(probePkgAt(GnoVerLatest, "var mut = 1"))
	if err == nil || !strings.Contains(err.Error(), qualifierNameMsg) {
		t.Fatalf("-v3-check on a 0.9 package: want the qualifier refusal, got %v", err)
	}
}

// checkQualifierRule wants v09 accepted and v010 refused by the keyword rule.
func checkQualifierRule(t *testing.T, v09, v010 *std.MemPackage) {
	t.Helper()
	if err := typeCheckProbe(v09); err != nil {
		t.Fatalf("0.9 refused an ordinary name: %v", err)
	}
	if err := typeCheckProbe(v010); err == nil || !strings.Contains(err.Error(), qualifierNameMsg) {
		t.Fatalf("0.10: want the qualifier refusal, got %v", err)
	}
}

// typeCheckProbe admits mpkg as the deploy gate does.
func typeCheckProbe(mpkg *std.MemPackage) error {
	_, err := TypeCheckMemPackage(mpkg, TypeCheckOptions{Getter: declNameImports, Mode: TCLatestStrict, ProdOnly: true})
	return err
}

// probePkg is the user package under admission in these tests.
func probePkg(body string) *std.MemPackage { return probePkgAt(GnoVerLatest, body) }

func probePkgAt(gno, body string) *std.MemPackage {
	const path = "gno.land/r/demo/probe"
	return &std.MemPackage{
		Type: MPUserProd, Name: "probe", Path: path,
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: genGnoMod(path, gno)},
			{Name: "a.gno", Body: "package probe\n\n" + body + "\n"},
		},
	}
}

// Packages whose NAME is reserved, for the import cases above. Each is a
// legal package on its own; it is the importer's implicit binding that the
// gate refuses.
var declNameImports = mockPackageGetter{
	reservedNamePkg("cur", "type Fake struct{}\n\nfunc (Fake) IsUser() bool { return true }\n\nfunc Previous() Fake { return Fake{} }"),
	reservedNamePkg("len", "var N = 5"),
	reservedNamePkg("scoped", "var N = 5"),
}

func reservedNamePkg(name, body string) *std.MemPackage {
	path := "gno.land/p/demo/" + name
	return &std.MemPackage{
		Type: MPUserProd, Name: name, Path: path,
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: "module = \"" + path + "\"\ngno = \"0.9\"\n"},
			{Name: name + ".gno", Body: "package " + name + "\n\n" + body + "\n"},
		},
	}
}

// Defs and Implicits are maps, so the offending binding is picked out of a
// randomized range. Two nodes must word the refusal identically.
func TestCheckDeclNamesIsDeterministic(t *testing.T) {
	mpkg := &std.MemPackage{
		Type: MPUserProd, Name: "probe", Path: "gno.land/r/demo/probe",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: "module = \"gno.land/r/demo/probe\"\ngno = \"0.9\"\n"},
			{Name: "a.gno", Body: `package probe

func A(len int) int { return len }
func B(cap int) int { return cap }
func C(a any) { switch copy := a.(type) { default: _ = copy } }
func D() { cur := 1; _ = cur }
`},
		},
	}
	seen := map[string]int{}
	for range 200 {
		_, err := TypeCheckMemPackage(mpkg, TypeCheckOptions{
			Getter: mockPackageGetter{}, Mode: TCLatestStrict, ProdOnly: true,
		})
		if err == nil {
			t.Fatal("accepted")
		}
		seen[err.Error()]++
	}
	if len(seen) != 1 {
		t.Fatalf("refusal worded %d different ways across 200 runs (%v); the message must not depend on map iteration order", len(seen), seen)
	}
}

// Source the chain already admitted must keep type-checking. A hardfork
// replays its history through InitChain, and gnoland-1's history holds
// deploys with builtin-named parameters — so without this the binary that
// adds the rule cannot replay the chain it is upgrading.
func TestCheckDeclNamesSkipsSourceAlreadyOnChain(t *testing.T) {
	// The shape live packages carry: Go's own Modf signature.
	const body = "func Modf(f float64) (int float64, frac float64) { return 1, 0.5 }"
	mpkg := func() *std.MemPackage {
		return probePkg(body)
	}
	base := TypeCheckOptions{Getter: mockPackageGetter{}, Mode: TCLatestStrict, ProdOnly: true}

	if _, err := TypeCheckMemPackage(mpkg(), base); err == nil {
		t.Fatal("a new deploy must still be refused")
	}

	onChain := base
	onChain.AlreadyOnChain = true
	if _, err := TypeCheckMemPackage(mpkg(), onChain); err != nil {
		t.Fatalf("source already on chain must still check: %v", err)
	}
}

// An import is already on chain: the gate must not judge it, and the
// main/init rewrite, which runs on imports too, must not refuse it either.
func TestCheckDeclNamesSkipsImports(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"reserved name", "func Modf(f float64) (int float64, frac float64) { return 1, 0.5 }"},
		{"init blank realm", "var N int\n\nfunc init(_ realm) { N = 7 }"},
		{"init builtin param", "func init(len int) {}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			importer := probePkg("import \"gno.land/p/demo/old\"\n\nvar _ = old.V")
			_, err := TypeCheckMemPackage(importer, TypeCheckOptions{
				Getter: mockPackageGetter{reservedNamePkg("old", "var V = 1\n\n"+tc.body)},
				Mode:   TCLatestStrict, ProdOnly: true,
			})
			if err != nil {
				t.Fatalf("an import already on chain was refused: %v", err)
			}
		})
	}
}

// A stdlib is never admitted: LoadStdlib type-checks it straight from the
// binary, and node start re-checks the stored copy. The gate does not run on
// it, so a stdlib keeps Go's own names, and the stored stdlib source, which
// is part of the app hash, never has to change for this rule.
func TestCheckDeclNamesSkipsStdlibs(t *testing.T) {
	mpkg := &std.MemPackage{
		Type: MPStdlibProd, Name: "math", Path: "math",
		Files: []*std.MemFile{
			{Name: "modf.gno", Body: "package math\n\nfunc Modf(f float64) (int float64, frac float64) { return 1, 0.5 }\n"},
		},
	}
	_, err := TypeCheckMemPackage(mpkg, TypeCheckOptions{Getter: mockPackageGetter{}, Mode: TCLatestStrict, ProdOnly: true})
	if err != nil {
		t.Fatalf("a stdlib is not an admission: %v", err)
	}
}

// `mut` before a value is refused by the deploy gate, as preprocess does.
func TestCheckMutOnValues(t *testing.T) {
	const decls = "type B struct{ V int }\ntype H struct{ B *B }\n"
	for _, body := range []string{
		"func f(h *H) { x := mut h.B; x.V = 5 }",
		"func f(b *B) { x := mut b; x.V = 1 }",
	} {
		err := typeCheckProbe(probePkgAt(GnoVerInterrealmV3, decls+body))
		if err == nil || !strings.Contains(err.Error(), "is not a type: mut qualifies a type") {
			t.Errorf("%s: want the mut-on-value refusal, got %v", body, err)
		}
	}
	for _, body := range []string{
		"type MB = mut *B\nfunc f(p mut *B, q MB, s mut []B, a mut any) { p.V = 1; q.V = 2 }",
		"type I interface{ M() }\ntype MI = mut I\nfunc f(i mut I, j MI) {}",
		"func f(b any) { if p, ok := b.(mut *B); ok { p.V = 1 } }",
		"type MS []int\nfunc f(s MS) int { t := mut MS(s); return len(t) }",
		// mut before a conversion or literal qualifies that operand (go2gno).
		"func f() int { return mut []B{{V: 42}}[0].V }",
	} {
		if err := typeCheckProbe(probePkgAt(GnoVerInterrealmV3, decls+body)); err != nil {
			t.Errorf("%s: refused a legal shape: %v", body, err)
		}
	}
}
