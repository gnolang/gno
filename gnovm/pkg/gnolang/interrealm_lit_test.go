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
			name: "array_of_realm",
			body: "func F(cur realm) { g := func() [1]realm { return [1]realm{cur} }; _ = g }",
			want: "result cannot hold a realm value: [1]realm",
		},
		{
			name: "map_key_realm",
			body: "func F() { g := func() map[realm]int { return nil }; _ = g }",
			want: "result cannot hold a realm value: map[realm]int",
		},
		{
			name: "nested_func_result",
			body: "func F() { g := func() func() func() realm { return nil }; _ = g }",
			want: "result cannot hold a realm value: func() func() realm",
		},
		{
			name: "nested_func_second_result",
			body: "func F() { g := func() func() (int, realm) { return nil }; _ = g }",
			want: "result cannot hold a realm value: func() (int, realm)",
		},
		{
			name: "iface_method_returns_realm",
			body: "type box struct{ r realm }\nfunc (b box) Get() realm { return b.r }\ntype G interface{ Get() realm }\nfunc F(cur realm) { g := func() G { return box{cur} }; _ = g }",
			want: "result cannot hold a realm value: G",
		},
		{
			name: "iface_method_returns_func_realm",
			body: "type G interface{ Get() func() realm }\nfunc F() { g := func() G { return nil }; _ = g }",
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
			name: "result_foreign_opaque_struct_still_refused",
			body: "import \"gno.land/p/demo/dep\"\nfunc F() { g := func() *dep.Opaque { return nil }; _ = g }",
			want: "result cannot hold a realm value: *gno.land/p/demo/dep.Opaque",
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
			// Parameters are left to run time (zrealm_cur_escape_r_outparam).
			name: "out_param_ptr",
			body: "func F() { g := func() func(*realm) { return nil }; _ = g }",
		},
		{
			name: "middleware_over_ctx_holding_realm",
			body: "type Ctx struct{ cur realm; out string }\nfunc F() { wrap := func(next func(c *Ctx)) func(c *Ctx) { return next }; _ = wrap }",
		},
		{
			name: "option_iface_over_config_holding_realm",
			body: "type config struct{ caller realm; limit int }\ntype Option interface{ apply(*config) }\nfunc F() { g := func(n int) Option { return nil }; _ = g }",
		},
		{
			name: "helper_over_env_holding_foreign_opaque",
			body: "import \"gno.land/p/demo/dep\"\ntype env struct{ t *dep.Opaque; seen []string }\nfunc F() { g := func(name string) func(e *env) { return nil }; _ = g }",
		},
		{
			name: "concrete_struct_with_crossing_sub_method",
			body: "type Vault struct{ name string }\nfunc (v Vault) Sub(cur realm) realm { return cur.Sub(v.name) }\nfunc F() { g := func() Vault { return Vault{name: \"a\"} }; _ = g }",
		},
		{
			name: "self_ref_clean_interface",
			body: "type I interface{ Next() I; Handle(cur realm) }\nfunc F() { g := func() I { return nil }; _ = g }",
		},
		{
			// Only gno0p9's seal marks realm.
			name: "own_seal_method_is_not_realm",
			body: "type fake interface{ seal() }\nfunc F() { g := func() fake { return nil }; _ = g }",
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

	// Channels, in every direction: whoever holds one may receive or send it on.
	for _, dir := range []types.ChanDir{types.SendRecv, types.RecvOnly, types.SendOnly} {
		if !typeHoldsRealm(types.NewChan(dir, sealed), map[types.Type]bool{}) {
			t.Fatalf("expected chan (dir %d) of realm to be refused", dir)
		}
	}

	// Tuple
	tup := types.NewTuple(
		types.NewVar(token.NoPos, nil, "", types.Typ[types.Int]),
		types.NewVar(token.NoPos, nil, "", sealed),
	)
	if !typeHoldsRealm(tup, map[types.Type]bool{}) {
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
		if got := typeHoldsRealm(tp, map[types.Type]bool{}); got != tc.want {
			t.Errorf("%s (%s): got %v, want %v", tc.fn, tp.Constraint(), got, tc.want)
		}
	}
}

type staticImporter map[string]*types.Package

func (m staticImporter) Import(path string) (*types.Package, error) {
	return m[path], nil
}
