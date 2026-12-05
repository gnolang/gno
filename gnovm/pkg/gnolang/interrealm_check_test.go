package gnolang

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runV3Check(t *testing.T, pkgPath string, src string, deps ...*PackageNode) (panicMsg string) {
	t.Helper()
	st := NewStore(nil, nil, nil)
	for _, d := range deps {
		pv := d.NewPackage(st.GetAllocator())
		st.SetCachePackage(pv)
	}

	m := NewMachineWithOptions(MachineOptions{
		PkgPath: pkgPath,
		Store:   st,
	})
	defer m.Release()

	fn := m.MustParseFileVersion("test.gno", src, true)
	pn := NewPackageNode(fn.PkgName, pkgPath, &FileSet{Files: []*FileNode{fn}})
	pn.SetAttribute(ATTR_INTERREALM_V3, true)

	defer func() {
		if r := recover(); r != nil {
			panicMsg = toStringPanic(r)
		}
	}()

	Preprocess(st, pn, fn)
	return ""
}

func toStringPanic(r any) string {
	switch v := r.(type) {
	case error:
		return v.Error()
	case string:
		return v
	default:
		return ""
	}
}

func buildAliceRealmPkg(t *testing.T) *PackageNode {
	t.Helper()
	st := NewStore(nil, nil, nil)
	m := NewMachineWithOptions(MachineOptions{
		PkgPath: "gno.land/r/alice/vault",
		Store:   st,
	})
	defer m.Release()

	src := `package vault

type Vault struct {
	Bal int
}

var GlobalVault = &Vault{Bal: 100}
var Arr = [2]int{1, 2}
var V = Vault{Bal: 1}
`
	fn := m.MustParseFile("vault.gno", src)
	pn := NewPackageNode("vault", "gno.land/r/alice/vault", &FileSet{Files: []*FileNode{fn}})
	Preprocess(st, pn, fn)
	return pn
}

func TestInterrealmV3Pass1BoundaryLawsAndR3(t *testing.T) {
	alice := buildAliceRealmPkg(t)

	tests := []struct {
		name       string
		pkgPath    string
		src        string
		deps       []*PackageNode
		wantErrSub string
	}{
		{
			name:    "LawB1_exported_realm_func_mut_param_refused",
			pkgPath: "gno.land/r/bob/app",
			src: `package app
type Box struct { V int }
func Bad(cur realm, b mut *Box) {}
`,
			wantErrSub: "Law B1",
		},
		{
			name:    "LawB1_exported_realm_func_mut_result_refused",
			pkgPath: "gno.land/r/bob/app",
			src: `package app
type Box struct { V int }
func Bad(cur realm) mut *Box { return &Box{} }
`,
			wantErrSub: "Law B1",
		},
		{
			name:    "LawB1_exported_noncrossing_mut_recv_refused",
			pkgPath: "gno.land/r/bob/app",
			src: `package app
type Counter struct { N int }
func (c mut *Counter) BadInc() { c.N++ }
`,
			wantErrSub: "Law B1",
		},
		{
			name:    "LawB1_exported_crossing_mut_recv_own_type_allowed",
			pkgPath: "gno.land/r/bob/app",
			src: `package app
type Counter struct { N int }
func (c mut *Counter) Inc(cur realm) { c.N++ }
`,
			wantErrSub: "",
		},
		{
			name:    "LawB2_exported_realm_func_scoped_param_refused",
			pkgPath: "gno.land/r/bob/app",
			src: `package app
func Bad(cur realm, cb scoped func()) {}
`,
			wantErrSub: "Law B2",
		},
		{
			name:    "LawB2_p_pkg_scoped_param_allowed",
			pkgPath: "gno.land/p/demo/iter",
			src: `package iter
func Each(cb scoped func(int)) { cb(1) }
`,
			wantErrSub: "",
		},
		{
			name:    "LawB2_return_scoped_func_refused",
			pkgPath: "gno.land/p/demo/iter",
			src: `package iter
func Bad() scoped func() { return nil }
`,
			wantErrSub: "Law B2",
		},
		{
			name:    "R3_defined_type_over_foreign_realm_struct_refused",
			pkgPath: "gno.land/r/eve/attack",
			deps:    []*PackageNode{alice},
			src: `package attack
import "gno.land/r/alice/vault"
type Evil vault.Vault
`,
			wantErrSub: "R3",
		},
		{
			name:    "R3_foreign_realm_struct_composite_lit_refused",
			pkgPath: "gno.land/r/eve/attack",
			deps:    []*PackageNode{alice},
			src: `package attack
import "gno.land/r/alice/vault"
func Forge() { _ = vault.Vault{Bal: 999} }
`,
			wantErrSub: "R3",
		},
		{
			name:    "R3_foreign_realm_struct_slice_refused",
			pkgPath: "gno.land/r/eve/attack",
			deps:    []*PackageNode{alice},
			src: `package attack
import "gno.land/r/alice/vault"
type Vaults []vault.Vault
`,
			wantErrSub: "R3",
		},
		{
			name:    "R3_foreign_realm_pointer_allowed",
			pkgPath: "gno.land/r/bob/app",
			deps:    []*PackageNode{alice},
			src: `package app
import "gno.land/r/alice/vault"
type Holder struct { V *vault.Vault }
func ReadBal(v *vault.Vault) int { return v.Bal }
`,
			wantErrSub: "",
		},
		{
			name:    "foreign_var_elem_write_refused",
			pkgPath: "gno.land/r/bob/app",
			deps:    []*PackageNode{alice},
			src: `package app
import "gno.land/r/alice/vault"
func Bad(cur realm) { vault.Arr[0] = 5 }
`,
			wantErrSub: "cannot mutate another package's variable",
		},
		{
			name:    "foreign_var_field_write_refused",
			pkgPath: "gno.land/r/bob/app",
			deps:    []*PackageNode{alice},
			src: `package app
import "gno.land/r/alice/vault"
func Bad(cur realm) { vault.V.Bal = 5 }
`,
			wantErrSub: "cannot mutate another package's variable",
		},
		{
			name:    "foreign_var_addr_read_allowed",
			pkgPath: "gno.land/r/bob/app",
			deps:    []*PackageNode{alice},
			src: `package app
import "gno.land/r/alice/vault"
func Good() int { p := &vault.Arr; return p[1] }
`,
			wantErrSub: "",
		},
		{
			// a closure in a range header is preprocessed early, so n
			// reaches the check as a selector of the own package
			name:    "own_var_via_pkg_selector_write_allowed",
			pkgPath: "gno.land/r/bob/app",
			src: `package app
var n int
func apply(f scoped func()) []int { f(); return nil }
func Good(cur realm) { for range apply(func() { n = 1 }) {} }
`,
			wantErrSub: "",
		},
		{
			name:    "own_var_via_pkg_selector_write_RO_refused",
			pkgPath: "gno.land/r/bob/app",
			src: `package app
var n int
func Bad() { for range func() []int { n = 1; return nil }() {} }
`,
			wantErrSub: "cannot mutate package global",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := runV3Check(t, tc.pkgPath, tc.src, tc.deps...)
			if tc.wantErrSub == "" {
				assert.Empty(t, got, "expected no error, got: %s", got)
			} else {
				require.NotEmpty(t, got, "expected error containing %q, got none", tc.wantErrSub)
				assert.True(t, strings.Contains(got, tc.wantErrSub), "expected %q in error %q", tc.wantErrSub, got)
			}
		})
	}
}

func TestInterrealmV3Pass2BodyRules(t *testing.T) {
	tests := []struct {
		name       string
		pkgPath    string
		src        string
		wantErrSub string
	}{
		{
			name:    "RO_realm_func_cannot_write_global",
			pkgPath: "gno.land/r/demo/app",
			src: `package app
var count int
func Bad() { count = 1 }
`,
			wantErrSub: "cannot mutate package global",
		},
		{
			name:    "RW_crossing_realm_func_can_write_global",
			pkgPath: "gno.land/r/demo/app",
			src: `package app
var count int
func Good(cur realm) { count = 1 }
`,
			wantErrSub: "",
		},
		{
			name:    "RO_realm_func_can_mutate_fresh_local",
			pkgPath: "gno.land/r/demo/app",
			src: `package app
type Box struct { V int }
func Good() int {
	b := &Box{V: 1}
	b.V = 2
	return b.V
}
`,
			wantErrSub: "",
		},
		{
			name:    "Poly_p_pkg_init_can_write_global_post_init_cannot",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
var g int
func init() { g = 42 }
func Bad() { g = 99 }
`,
			wantErrSub: "cannot mutate package global",
		},
		{
			name:    "Poly_p_pkg_ro_param_write_refused",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type Box struct { V int }
func Bad(b *Box) { b.V = 1 }
`,
			wantErrSub: "read-only reference",
		},
		{
			name:    "Poly_p_pkg_mut_param_write_allowed",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type Box struct { V int }
func Good(b mut *Box) { b.V = 1 }
`,
			wantErrSub: "",
		},
		{
			name:    "RO_to_mut_coercion_refused",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type Box struct { V int }
func Set(b mut *Box) { b.V = 1 }
func Bad(b *Box) { Set(b) }
`,
			wantErrSub: "read-only value",
		},
		{
			name:    "Mut_to_ro_coercion_allowed",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type Box struct { V int }
func Get(b *Box) int { return b.V }
func Good(b mut *Box) int { return Get(b) }
`,
			wantErrSub: "",
		},
		{
			name:    "Deep_ROProject_through_struct_field_refused",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type Holder struct { Items mut []int }
func Bad(h *Holder) { h.Items[0] = 1 }
`,
			wantErrSub: "read-only reference",
		},
		{
			name:    "Scoped_cb_can_mutate_captured_local_and_method_value",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type Counter struct { N int }
func (c mut *Counter) Add(d int) { c.N += d }
func Each(cb scoped func(int)) { cb(5) }
func Good() int {
	c := &Counter{}
	Each(func(x int) { c.N += x })
	Each(c.Add)
	return c.N
}
`,
			wantErrSub: "",
		},
		{
			name:    "Mut_method_value_cannot_escape_via_return",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type Counter struct { N int }
func (c mut *Counter) Add(d int) { c.N += d }
func Bad(c mut *Counter) func(int) {
	return c.Add
}
`,
			wantErrSub: "cannot escape",
		},
		{
			name:    "Scoped_cb_cannot_escape_via_defer",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
func Bad(cb scoped func()) {
	defer cb()
}
`,
			wantErrSub: "cannot escape",
		},
		{
			name:    "Scoped_cb_cannot_escape_via_composite_lit",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
func Bad(cb scoped func()) {
	_ = []any{cb}
}
`,
			wantErrSub: "cannot escape",
		},
		{
			name:    "Escapable_closure_cannot_mutate_outer_var",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
func Bad() func() {
	x := 0
	return func() { x = 1 }
}
`,
			wantErrSub: "read-only reference",
		},
		{
			name:    "BucketB_mut_assert_on_plain_any_refused",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type Box struct { V int }
func Bad(a any) {
	b := a.(mut *Box)
	b.V = 1
}
`,
			wantErrSub: "requires mut any",
		},
		{
			name:    "BucketB_mut_assert_in_RO_mode_refused",
			pkgPath: "gno.land/r/demo/app",
			src: `package app
type Box struct { V int }
func bad(a mut any) {
	b := a.(mut *Box)
	b.V = 1
}
`,
			wantErrSub: "in read-only mode",
		},
		{
			name:    "BucketB_mut_assert_on_mut_any_in_Poly_allowed",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type Box struct { V int }
func Good(a mut any) {
	b, ok := a.(mut *Box)
	if ok {
		b.V = 1
	}
}
`,
			wantErrSub: "",
		},
		// A writable alias keeps its element types: a slot is read and written.
		{
			name:    "Conv_alias_dropping_elem_mut_is_read_only",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type T struct { N int }
type Ptrs []*T
func Bad(a mut []mut *T, ro *T) {
	b := Ptrs(a)
	b[0] = ro
	a[0].N = 1
}
`,
			wantErrSub: "read-only reference",
		},
		{
			name:    "Conv_alias_adding_elem_mut_is_read_only",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type T struct { N int }
type MPtrs []mut *T
func Bad(a mut []*T) {
	b := MPtrs(a)
	b[0].N = 1
}
`,
			wantErrSub: "read-only reference",
		},
		{
			name:    "Conv_alias_dropping_field_mut_is_read_only",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type T struct { N int }
type Box struct { P mut *T }
type View struct { P *T }
func Bad(p mut *Box, ro *T) {
	v := (*View)(p)
	v.P = ro
	p.P.N = 1
}
`,
			wantErrSub: "read-only reference",
		},
		{
			name:    "Conv_alias_adding_map_value_mut_is_read_only",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type T struct { N int }
type MM map[string]mut *T
func Bad(m mut map[string]*T) {
	w := MM(m)
	w["k"].N = 1
}
`,
			wantErrSub: "read-only reference",
		},
		{
			name:    "Conv_alias_adding_map_key_mut_is_read_only",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type T struct { N int }
type MK map[mut *T]int
func Bad(m mut map[*T]int) {
	w := MK(m)
	for k := range w {
		k.N = 1
	}
}
`,
			wantErrSub: "read-only reference",
		},
		{
			name:    "Conv_to_interface_stays_read_only",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
type T struct { N int }
func Bad(p mut *T) {
	a := any(p)
	q := a.(mut *T)
	q.N = 1
}
`,
			wantErrSub: "on read-only interface",
		},
		// A := local from a writable conversion is mut, as after make; a typed var is not.
		{
			name:    "Conv_local_is_mut_like_make",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
func trim(b []byte) []byte { return b[1:] }
func F(s string) {
	b := []byte(s)
	b = trim(b)
}
`,
			wantErrSub: "cannot pass or assign read-only value",
		},
		{
			name:    "Conv_typed_var_stays_read_only",
			pkgPath: "gno.land/p/demo/lib",
			src: `package lib
func trim(b []byte) []byte { return b[1:] }
func F(s string) {
	var b []byte = []byte(s)
	b = trim(b)
}
`,
			wantErrSub: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := runV3Check(t, tc.pkgPath, tc.src)
			if tc.wantErrSub == "" {
				assert.Empty(t, got, "expected no error, got: %s", got)
			} else {
				require.NotEmpty(t, got, "expected error containing %q, got none", tc.wantErrSub)
				assert.True(t, strings.Contains(got, tc.wantErrSub), "expected %q in error %q", tc.wantErrSub, got)
			}
		})
	}
}

func TestInterrealmV3CrossingStampAndBucketBOwnerCheck(t *testing.T) {
	t.Parallel()

	pidA := PkgIDFromPkgPath("gno.land/r/alice/a")
	pidB := PkgIDFromPkgPath("gno.land/r/bob/b")
	rlmA := &Realm{ID: pidA, Path: "gno.land/r/alice/a"}
	rlmB := &Realm{ID: pidB, Path: "gno.land/r/bob/b"}

	// Create a fresh (unreal) StructValue wrapped in a PointerValue.
	sv := &StructValue{Fields: []TypedValue{{T: IntType}}}
	tv := TypedValue{
		T: &PointerType{Elt: &StructType{}},
		V: PointerValue{TV: &TypedValue{T: &StructType{}, V: sv}, Base: sv},
	}

	// Before crossing stamp, object is Fresh -> mutable in any writable realm.
	m := &Machine{Realm: rlmA, Stage: StageRun}
	assert.True(t, checkMutAssertOwner(m, &tv), "fresh object allowed in realm A")
	m.Realm = rlmB
	assert.True(t, checkMutAssertOwner(m, &tv), "fresh object allowed in realm B before crossing")

	// Apply Crossing Stamp leaving realm A.
	m.stampCrossingValues(pidA, tv)
	owner, owned := m.objectEffectiveOwner(sv)
	assert.True(t, owned)
	assert.Equal(t, pidA, owner)

	// After Crossing Stamp: realm A still owns it; realm B is rejected!
	m.Realm = rlmA
	assert.True(t, checkMutAssertOwner(m, &tv), "stamped object still mutable in owning realm A")
	m.Realm = rlmB
	assert.False(t, checkMutAssertOwner(m, &tv), "stamped object must be rejected by Bucket B check in realm B")
}
