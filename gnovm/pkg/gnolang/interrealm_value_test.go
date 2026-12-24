package gnolang

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"
	"time"
)

const realmValueSrcA = `package a

type T struct{ N int }
type A [2]T
type PE struct{}
type W struct{ *T }
type L []T
type D map[string]T
type R []R
type P *T

func (t T) Val() int      { return t.N }
func (*PE) Error() string { return "" }

func Get() T          { return T{} }
func Take(t T)        {}
func TakeAny(x any)   {}
func TakePtr(t *T)    {}
func Slice() []T      { return nil }
func Map() map[T]T    { return nil }
func Chan() chan T    { return nil }

var Anon = struct{ n int }{}
var AnonX = struct{ N int }{}
`

// TestRealmValue type-checks a file of realm gno.land/r/b importing realm
// gno.land/r/a and asserts where checkRealmValues reports ("line:col" in b).
func TestRealmValue(t *testing.T) {
	cases := []struct {
		name string
		body string // after "package b\n\nimport \"gno.land/r/a\"\n\n" (line 5)
		self string // realm the file runs in; default gno.land/r/b
		want []string
	}{
		// M2: a type switch binds v to a.T in that clause only
		{"case_clause", "func f(x any) {\n\tswitch v := x.(type) {\n\tcase a.T:\n\tcase *a.T:\n\t\t_ = v\n\t}\n}", "", []string{"7:2"}},
		{"case_clause_ptr", "func f(x any) {\n\tswitch v := x.(type) {\n\tcase *a.T:\n\t\t_ = v\n\t}\n}", "", nil},
		// M4: an unnamed struct argument becomes an a.T parameter
		{"implicit_arg", "func f() { a.Take(struct{ N int }{1}) }", "", []string{"5:19"}},
		{"implicit_arg_any", "func f() { a.TakeAny(struct{ N int }{1}) }", "", nil},
		// M5: an unnamed result or parameter has no identifier to judge
		{"signature_result", "func f() a.T { panic(0) }", "", []string{"5:10"}},
		{"signature_param", "var g = func(a.T) {}", "", []string{"5:14"}},
		{"signature_ptr", "func f(*a.T) *a.T { return nil }", "", nil},
		// M8: a filetest checked as b but running in realm a holds a's value
		{"own_realm_by_path", "var v a.T", "gno.land/r/a", nil},
		{"other_realm_by_path", "var v a.T", "", []string{"5:5"}},
		// M9..M15: types holding a.T or a.A by value
		{"named_array", "var v a.A", "", []string{"5:5"}},
		{"named_array_ptr", "var v *a.A", "", nil},
		{"array_of_struct", "var v [2]a.T", "", []string{"5:5"}},
		{"array_of_ptr", "var v [2]*a.T", "", nil},
		{"slice", "var v []a.T", "", []string{"5:5"}},
		{"slice_of_ptr", "var v []*a.T", "", nil},
		{"map_key", "var v map[a.T]int", "", []string{"5:5"}},
		{"map_key_ptr", "var v map[*a.T]int", "", nil},
		{"map_elem", "var v map[int]a.T", "", []string{"5:5"}},
		{"map_elem_ptr", "var v map[int]*a.T", "", nil},
		{"chan", "var v chan a.T", "", []string{"5:5"}},
		{"chan_ptr", "var v chan *a.T", "", nil},
		{"struct_field", "var v struct{ F a.T }", "", []string{"5:5", "5:15"}},
		{"struct_field_ptr", "var v struct{ F *a.T }", "", nil},
		// a pointer to a container holds what the container holds; a pointer
		// to a value (or to an array or struct of them) holds none
		{"ptr_map_elem", "var v *map[int]a.T", "", []string{"5:5"}},
		{"ptr_slice", "var v *[]a.T", "", []string{"5:5"}},
		{"ptr_array_of_map", "var v *[2]map[int]a.T", "", []string{"5:5"}},
		{"ptr_struct_of_slice", "var v *struct{ F []a.T }", "", []string{"5:5", "5:16"}},
		{"ptr_array", "var v *[2]a.T", "", nil},
		{"ptr_named_array", "var v *a.A", "", nil},
		{"ptr_struct", "var v *struct{ F a.T }", "", []string{"5:16"}}, // the field
		// a named slice or map holds what its elements hold
		{"named_slice", "var v a.L", "", []string{"5:5"}},
		{"named_map", "var v a.D", "", []string{"5:5"}},
		{"named_map_ptr", "var v *a.D", "", []string{"5:5"}},
		{"named_map_own", "type M a.D", "", []string{"5:6"}},
		{"named_self_ref", "var v a.R", "", nil},
		{"named_ptr", "var v a.P", "", nil},
		{"new_map", "func f() { p := new(map[int]a.T); _ = p }", "", []string{"5:12", "5:17", "5:39"}},
		{"ref_map_lit", "func f() { p := &map[int]a.T{}; _ = p }", "", []string{"5:12", "5:17", "5:18", "5:37"}},
		{"ref_map_lit_index", "func f() { _ = (*&map[int][2]a.T{})[0] }", "", []string{"5:16", "5:18", "5:19"}},
		{"interface", "func f(p *a.T) { var v any = p; _ = v }", "", nil},
		{"ref_struct_lit", "func f() { var v any = &a.T{}; _ = v }", "", []string{"5:25"}},
		{"new_struct", "func f() { _ = new(a.T) }", "", []string{"5:16"}},
		{"field_read_of_temporary", "var n = a.Get().N", "", nil},
		// conversion to an interface target holds nothing: accepted
		{"conv_any_ptr", "func f(p *a.T) { _ = any(p) }", "", nil},
		{"conv_error_ptr", "func f(pe *a.PE) { _ = error(pe) }", "", nil},
		{"conv_named_iface", "type S interface{ Val() int }\nfunc f(p *a.T) { _ = S(p) }", "", nil},
		{"conv_slice_of_ptr", "func f(p *a.T) { _ = []any{p} }", "", nil},
		{"conv_ptr_to_array", "func f(p *[2]a.T) { _ = any(p) }", "", nil},
		{"conv_named_pointer", "type P *a.T\nfunc f(p P) { _ = any(p) }", "", nil},
		// ...but a value operand stays refused, now at the operand only
		{"conv_any_star_ptr", "func f(p *a.T) { _ = any(*p) }", "", []string{"5:26"}},
		{"conv_any_value_call", "func f() { _ = any(a.Get()) }", "", []string{"5:20"}},
		// a dereference copies the value
		{"deref_discard", "func f(p *a.T) { _ = *p }", "", []string{"5:22"}},
		// a type assertion result is judged like any value: held, refused; read through, accepted
		{"assert_held", "func f(x any) { t := x.(a.T); _ = t }", "", []string{"5:17", "5:22", "5:35"}},
		{"assert_read", "func f(x any) int { return x.(a.T).N }", "", nil},
		// a value-receiver method not called where it stands keeps a copy
		{"mv_ptr", "func f(p *a.T) { _ = p.Val }", "", []string{"5:24"}},
		{"mv_defer", "func f(p *a.T) { defer p.Val() }", "", []string{"5:26"}},
		{"mv_arg", "func g(func() int) {}\nfunc f(p *a.T) { g(p.Val) }", "", []string{"6:22"}},
		{"mv_return", "func f(p *a.T) func() int { return p.Val }", "", []string{"5:38"}},
		{"mv_promoted", "func f(w *a.W) { _ = w.Val }", "", []string{"5:24"}},
		{"mv_own_embed", "type L struct{ *a.T }\nfunc f(l L) { _ = l.Val }", "", []string{"6:21"}},
		{"mv_call", "func f(p *a.T) int { return p.Val() }", "", nil},
		{"mv_paren_call", "func f(p *a.T) int { return (p.Val)() }", "", nil},
		{"mv_defer_closure", "func f(p *a.T) { defer func() { p.Val() }() }", "", nil},
		{"mv_closure", "func f(p *a.T) func() int { return func() int { return p.Val() } }", "", nil},
		{"mv_ptr_recv", "func f(p *a.PE) { _ = p.Error }", "", nil},
		{"mv_iface", "func f(p *a.T) { var s interface{ Val() int } = p; _ = s.Val }", "", nil},
		{"method_expr", "var g = a.T.Val", "", nil},
		{"mv_own_realm", "func f(p *a.T) { _ = p.Val }", "gno.land/r/a", nil},
		// a range clause assigning existing places copies each key and element
		{"range_assign_slice", "func f() {\n\tvar v any\n\tfor _, v = range a.Slice() {\n\t}\n\t_ = v\n}", "", []string{"7:9"}},
		{"range_assign_map", "func f() {\n\tvar k, v any\n\tfor k, v = range a.Map() {\n\t}\n\t_, _ = k, v\n}", "", []string{"7:6", "7:9"}},
		{"range_assign_chan", "func f() {\n\tvar v any\n\tfor v = range a.Chan() {\n\t}\n\t_ = v\n}", "", []string{"7:6"}},
		{"range_assign_array_ptr", "func f(p *a.A) {\n\tvar v any\n\tfor _, v = range p {\n\t}\n\t_ = v\n}", "", []string{"7:9"}},
		{"range_assign_field", "type S struct{ X any }\nfunc f(s *S) {\n\tfor _, s.X = range a.Slice() {\n\t}\n}", "", []string{"7:9"}},
		{"range_assign_same_type", "func f() {\n\tvar v a.T\n\tfor _, v = range a.Slice() {\n\t}\n\t_ = v\n}", "", []string{"6:6", "7:9", "9:6"}},
		{"range_assign_blank", "func f() {\n\tfor _, _ = range a.Slice() {\n\t}\n}", "", nil},
		{"range_assign_index", "func f() {\n\tvar i int\n\tfor i = range a.Slice() {\n\t}\n\t_ = i\n}", "", nil},
		{"range_assign_string", "var _ *a.T\nfunc f() {\n\tvar v any\n\tfor _, v = range \"ab\" {\n\t}\n\t_ = v\n}", "", nil},
		{"range_assign_own_realm", "func f() {\n\tvar v any\n\tfor _, v = range a.Slice() {\n\t}\n\t_ = v\n}", "gno.land/r/a", nil},
		{"range_define", "func f() {\n\tfor _, v := range a.Slice() {\n\t\t_ = v\n\t}\n}", "", []string{"6:9", "7:7"}},
		// an unexported field ties an unnamed struct to the realm declaring it
		{"anon_unexported", "var v = a.Anon", "", []string{"5:5", "5:9"}},
		{"anon_unexported_ptr", "var p = &a.Anon", "", nil},
		{"anon_exported", "var v = a.AnonX", "", nil},
		{"anon_own_unexported", "var _ *a.T\nvar v = struct{ n int }{}", "", nil},
	}

	fset := token.NewFileSet()
	fa, err := parser.ParseFile(fset, "a.go", realmValueSrcA, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkgA, err := (&types.Config{Importer: importer.Default()}).Check("gno.land/r/a", fset, []*ast.File{fa}, nil)
	if err != nil {
		t.Fatal(err)
	}
	imp := importerFunc(func(path string) (*types.Package, error) {
		if path == "gno.land/r/a" {
			return pkgA, nil
		}
		return nil, fmt.Errorf("unknown import %q", path)
	})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "package b\n\nimport \"gno.land/r/a\"\n\n" + tc.body + "\n"
			fb, err := parser.ParseFile(fset, "b.go", src, 0)
			if err != nil {
				t.Fatal(err)
			}
			info := newRealmValueInfo()
			pkgB, err := (&types.Config{Importer: imp}).Check("gno.land/r/b", fset, []*ast.File{fb}, info)
			if err != nil {
				t.Fatal(err)
			}
			self := tc.self
			if self == "" {
				self = "gno.land/r/b"
			}
			var got []string
			for _, e := range checkRealmValues(fset, []*ast.File{fb}, info, pkgB, self) {
				p := fset.Position(e.(types.Error).Pos)
				got = append(got, fmt.Sprintf("%d:%d", p.Line, p.Column))
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("reports at %v, want %v", got, tc.want)
			}
		})
	}
}

type importerFunc func(string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) { return f(path) }

// A filetest with type errors leaves expressions untyped (nil type).
func TestRealmValueNilType(t *testing.T) {
	if got := derefType(nil); got != nil {
		t.Errorf("derefType(nil) = %v, want nil", got)
	}
	if got := foreignRealmValue(nil, realmSelf{}); got != nil {
		t.Errorf("foreignRealmValue(nil) = %v, want nil", got)
	}
}

// A deep DAG of unnamed structs (each level points four times at the one
// below) must be walked once per type, not once per path; a foreign value at
// the bottom is still found.
func TestRealmValueSharedTypesLinear(t *testing.T) {
	fset := token.NewFileSet()
	fa, err := parser.ParseFile(fset, "a.go", realmValueSrcA, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkgA, err := (&types.Config{Importer: importer.Default()}).Check("gno.land/r/a", fset, []*ast.File{fa}, nil)
	if err != nil {
		t.Fatal(err)
	}
	imp := importerFunc(func(string) (*types.Package, error) { return pkgA, nil })
	for _, leaf := range []string{"X int", "X []a.T"} {
		var sb strings.Builder
		fmt.Fprintf(&sb, "package b\n\nimport \"gno.land/r/a\"\n\nvar _ *a.T\n\ntype S0 = struct{ %s }\n", leaf)
		const depth = 30
		for i := 1; i <= depth; i++ {
			fmt.Fprintf(&sb, "type S%d = struct{ A, B, C, D *S%d }\n", i, i-1)
		}
		fmt.Fprintf(&sb, "var V *S%d\n", depth)
		fb, err := parser.ParseFile(fset, "b.go", sb.String(), 0)
		if err != nil {
			t.Fatal(err)
		}
		info := newRealmValueInfo()
		pkgB, err := (&types.Config{Importer: imp}).Check("gno.land/r/b", fset, []*ast.File{fb}, info)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		errs := checkRealmValues(fset, []*ast.File{fb}, info, pkgB, "gno.land/r/b")
		got := foreignRealmValue(pkgB.Scope().Lookup("V").Type(), realmSelf{pkgB, "gno.land/r/b"})
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("%s: took %v", leaf, d)
		}
		if leaf == "X int" && (len(errs) != 0 || got != nil) {
			t.Errorf("%s: reports %v, V holds %v; want none", leaf, errs, got)
		}
		if leaf != "X int" && (got == nil || got.String() != "gno.land/r/a.T") {
			t.Errorf("%s: V holds %v, want gno.land/r/a.T", leaf, got)
		}
	}
}
