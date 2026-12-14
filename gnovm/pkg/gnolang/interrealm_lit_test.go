package gnolang

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/std"
)

func TestCheckLitRealmResults(t *testing.T) {
	dep := &std.MemPackage{
		Type: MPUserProd, Name: "dep", Path: "gno.land/p/demo/dep",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: "module = \"gno.land/p/demo/dep\"\ngno = \"0.9\"\n"},
			{Name: "dep.gno", Body: `package dep

type Opaque struct { r realm }
type Exposed struct { R realm }
type innerExposed struct { R realm }
type OuterExposed struct { innerExposed }
type innerOpaque struct { r realm }
type OuterOpaque struct { innerOpaque }
`},
		},
	}
	opts := TypeCheckOptions{
		Getter:   mockPackageGetter{dep},
		Mode:     TCLatestStrict,
		ProdOnly: true,
	}

	refuse := []struct {
		name string
		body string
		want string
	}{
		{
			name: "iface_method_returns_realm",
			body: "type box struct{ r realm }\nfunc (b box) Get() realm { return b.r }\ntype G interface{ Get() realm }\nfunc F(cur realm) { g := func() G { return box{cur} }; _ = g }",
			want: "result cannot hold a realm value: G",
		},
		{
			name: "iface_supertype_sub_realm",
			body: "func F(cur realm) { g := func() interface{ Sub(string) realm } { return cur }; _ = g }",
			want: "result cannot hold a realm value: interface{Sub(string) realm}",
		},
		{
			name: "iface_supertype_previous_realm",
			body: "func F(cur realm) { g := func() interface{ Previous() realm } { return cur }; _ = g }",
			want: "result cannot hold a realm value: interface{Previous() realm}",
		},
		{
			name: "iface_method_outparam",
			body: "type W interface{ WriteTo(*realm) }\nfunc F() { g := func() W { return nil }; _ = g }",
			want: "result cannot hold a realm value: W",
		},
		{
			name: "sig_result_out_ptr",
			body: "var f func(*realm)\nfunc F() { g := func() func(*realm) { return f }; _ = g }",
			want: "result cannot hold a realm value: func(*realm)",
		},
		{
			name: "sig_result_out_slice",
			body: "var f func([]realm)\nfunc F() { g := func() func([]realm) { return f }; _ = g }",
			want: "result cannot hold a realm value: func([]realm)",
		},
		{
			name: "sig_result_out_map_val",
			body: "var f func(map[int]realm)\nfunc F() { g := func() func(map[int]realm) { return f }; _ = g }",
			want: "result cannot hold a realm value: func(map[int]realm)",
		},
		{
			name: "sig_result_out_map_key",
			body: "var f func(map[realm]struct{})\nfunc F() { g := func() func(map[realm]struct{}) { return f }; _ = g }",
			want: "result cannot hold a realm value: func(map[realm]struct{})",
		},
		{
			name: "sig_result_out_struct_ptr",
			body: "type S struct{ Out *realm }\nvar f func(S)\nfunc F() { g := func() func(S) { return f }; _ = g }",
			want: "result cannot hold a realm value: func(S)",
		},
		{
			name: "sig_result_out_variadic_realm",
			body: "var f func(...realm)\nfunc F() { g := func() func(...realm) { return f }; _ = g }",
			want: "result cannot hold a realm value: func(...realm)",
		},
		{
			name: "sig_result_out_own_unexported_struct",
			body: "type box struct{ r realm }\nvar f func(*box)\nfunc F() { g := func() func(*box) { return f }; _ = g }",
			want: "result cannot hold a realm value: func(*box)",
		},
		{
			name: "sig_result_out_foreign_exported_field",
			body: "import \"gno.land/p/demo/dep\"\nvar f func(*dep.Exposed)\nfunc F() { g := func() func(*dep.Exposed) { return f }; _ = g }",
			want: "result cannot hold a realm value: func(*gno.land/p/demo/dep.Exposed)",
		},
		{
			name: "sig_result_out_foreign_promoted_exported_field",
			body: "import \"gno.land/p/demo/dep\"\nvar f func(*dep.OuterExposed)\nfunc F() { g := func() func(*dep.OuterExposed) { return f }; _ = g }",
			want: "result cannot hold a realm value: func(*gno.land/p/demo/dep.OuterExposed)",
		},
		{
			name: "result_foreign_opaque_struct_still_refused",
			body: "import \"gno.land/p/demo/dep\"\nfunc F() { g := func() *dep.Opaque { return nil }; _ = g }",
			want: "result cannot hold a realm value: *gno.land/p/demo/dep.Opaque",
		},
		{
			name: "named_box_with_out_ptr_field",
			body: "type Box struct{ fill func(*realm) }\nfunc (b Box) Get() realm { var r realm; b.fill(&r); return r }\nfunc F() { g := func() Box { return Box{} }; _ = g }",
			want: "result cannot hold a realm value: Box",
		},
	}

	for _, tc := range refuse {
		t.Run("refuse_"+tc.name, func(t *testing.T) {
			_, err := TypeCheckMemPackage(probePkg(tc.body), opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}

	allow := []struct {
		name string
		body string
	}{
		{
			name: "crossing_func_factory",
			body: "func F() { g := func() func(cur realm) { return nil }; _ = g }",
		},
		{
			name: "crossing_func_returning_string",
			body: "func F() { g := func() func(cur realm) string { return nil }; _ = g }",
		},
		{
			name: "crossing_iface_handler",
			body: "type H interface{ Handle(cur realm, msg string) error }\nfunc F() { g := func() H { return nil }; _ = g }",
		},
		{
			name: "crossing_callback_registrar",
			body: "func F() { g := func() func(cb func(cur realm) error) { return nil }; _ = g }",
		},
		{
			name: "byval_realm_param",
			body: "func F() { g := func(_ int, r realm) string { return r.PkgPath() }; _ = g }",
		},
		{
			name: "byval_struct_realm_param",
			body: "type S struct{ R realm }\nfunc F() { g := func() func(s S) string { return nil }; _ = g }",
		},
		{
			name: "foreign_opaque_struct_param_like_testing_T",
			body: "import \"gno.land/p/demo/dep\"\nfunc F() { g := func() func(*dep.Opaque) { return nil }; _ = g }",
		},
		{
			name: "foreign_embedded_opaque_struct_param",
			body: "import \"gno.land/p/demo/dep\"\nfunc F() { g := func() func(*dep.OuterOpaque) { return nil }; _ = g }",
		},
		{
			name: "concrete_struct_with_crossing_sub_method",
			body: "type Vault struct{ name string }\nfunc (v Vault) Sub(cur realm) realm { return cur.Sub(v.name) }\nfunc F() { g := func() Vault { return Vault{name: \"a\"} }; _ = g }",
		},
		{
			name: "self_ref_clean_interface",
			body: "type I interface{ Next() I; Handle(cur realm) }\nfunc F() { g := func() I { return nil }; _ = g }",
		},
	}

	for _, tc := range allow {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			if _, err := TypeCheckMemPackage(probePkg(tc.body), opts); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestTypeHoldsRealmGoTypesNodes(t *testing.T) {
	// Build gnobuiltins/gno0p9.realm directly in go/types to exercise node
	// kinds that Gno's own parser/preprocessor rejects (chan, generics, tuple, union).
	gnoPkg := types.NewPackage("gnobuiltins/gno0p9", "gno0p9")
	seal := types.NewFunc(token.NoPos, gnoPkg, "seal", types.NewSignatureType(nil, nil, nil, nil, nil, false))
	sealedIface := types.NewInterfaceType([]*types.Func{seal}, nil).Complete()
	sealed := types.NewNamed(types.NewTypeName(token.NoPos, gnoPkg, "realm", nil), sealedIface, nil)

	// Channels
	if !typeHoldsRealm(types.NewChan(types.SendRecv, sealed), newRealmWalk(nil)) {
		t.Fatal("expected chan realm to be refused")
	}
	if !typeHoldsRealm(types.NewChan(types.RecvOnly, sealed), newRealmWalk(nil)) {
		t.Fatal("expected <-chan realm to be refused")
	}
	if typeHoldsRealm(types.NewChan(types.SendOnly, sealed), newRealmWalk(nil)) {
		t.Fatal("expected chan<- realm to be allowed")
	}
	if !typeHoldsRealm(types.NewChan(types.SendOnly, types.NewPointer(sealed)), newRealmWalk(nil)) {
		t.Fatal("expected chan<- *realm to be refused")
	}
	// Channel as a function parameter
	sendCh := types.NewSignatureType(nil, nil, nil, types.NewTuple(types.NewVar(token.NoPos, nil, "", types.NewChan(types.SendOnly, sealed))), nil, false)
	if !typeHoldsRealm(sendCh, newRealmWalk(nil)) {
		t.Fatal("expected func(chan<- realm) to be refused")
	}
	recvCh := types.NewSignatureType(nil, nil, nil, types.NewTuple(types.NewVar(token.NoPos, nil, "", types.NewChan(types.RecvOnly, sealed))), nil, false)
	if typeHoldsRealm(recvCh, newRealmWalk(nil)) {
		t.Fatal("expected func(<-chan realm) to be allowed")
	}

	// Tuple
	tup := types.NewTuple(
		types.NewVar(token.NoPos, nil, "", types.Typ[types.Int]),
		types.NewVar(token.NoPos, nil, "", sealed),
	)
	if !typeHoldsRealm(tup, newRealmWalk(nil)) {
		t.Fatal("expected (int, realm) tuple to be refused")
	}

	// TypeParam + Union constraints via go/types
	src := `package p
import "gnobuiltins/gno0p9"
func f1[T gno0p9.Realm](x T) T { return x }
func f2[T struct{ R gno0p9.Realm } | int](x T) T { return x }
func f3[T ~[]gno0p9.Realm](x T) T { return x }
func f4[T int | string](x T) T { return x }
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	gnoPkg.Scope().Insert(types.NewTypeName(token.NoPos, gnoPkg, "Realm", sealed))
	gnoPkg.MarkComplete()
	conf := types.Config{Importer: staticImporter{"gnobuiltins/gno0p9": gnoPkg}}
	pkg, err := conf.Check("example/p", fset, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		fn   string
		want bool
	}{{"f1", true}, {"f2", true}, {"f3", true}, {"f4", false}} {
		tp := pkg.Scope().Lookup(tc.fn).Type().(*types.Signature).TypeParams().At(0)
		if got := typeHoldsRealm(tp, newRealmWalk(pkg)); got != tc.want {
			t.Errorf("%s (%s): got %v, want %v", tc.fn, tp.Constraint(), got, tc.want)
		}
	}
}

type staticImporter map[string]*types.Package

func (m staticImporter) Import(path string) (*types.Package, error) {
	return m[path], nil
}
