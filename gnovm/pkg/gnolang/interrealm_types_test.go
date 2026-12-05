package gnolang

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInterrealmTypeQualifiersParse(t *testing.T) {
	t.Parallel()

	src := `package testpkg

type Box struct {
	V int
}

type Writer interface {
	Write(b []byte) (int, error)
}

func MutPtr(p mut *Box, q *Box) {}
func MutSliceMap(s mut []int, m mut map[string]int) {}
func MutAnyAndIface(a mut any, w mut Writer, r Writer) {}
func ScopedCb(cb scoped func(x int) bool) {}
func MultiParam(a, b mut *Box) {}
func Variadic(w mut ...string) {}
func ROVariadic(r ...string) {}
func AssertMut(a mut any) *Box {
	p := a.(mut *Box)
	return p
}
`
	m := NewMachine("testpkg", nil)
	defer m.Release()

	fn, err := m.ParseFileVersion("test.gno", src, true)
	require.NoError(t, err)

	findFunc := func(name Name) *FuncDecl {
		for _, d := range fn.Decls {
			if fd, ok := d.(*FuncDecl); ok && fd.Name == name {
				return fd
			}
		}
		t.Fatalf("func %s not found", name)
		return nil
	}

	// MutPtr: p is mut *Box, q is *Box (read-only).
	fd := findFunc("MutPtr")
	require.Len(t, fd.Type.Params, 2)
	pStar, ok := fd.Type.Params[0].Type.(*StarExpr)
	require.True(t, ok)
	assert.True(t, pStar.IsMut(), "p should be mut *Box")
	qStar, ok := fd.Type.Params[1].Type.(*StarExpr)
	require.True(t, ok)
	assert.False(t, qStar.IsMut(), "q should be ro *Box")

	// MutSliceMap: s is mut []int, m is mut map[string]int.
	fd = findFunc("MutSliceMap")
	require.Len(t, fd.Type.Params, 2)
	sSlice, ok := fd.Type.Params[0].Type.(*SliceTypeExpr)
	require.True(t, ok)
	assert.True(t, sSlice.IsMut(), "s should be mut []int")
	mMap, ok := fd.Type.Params[1].Type.(*MapTypeExpr)
	require.True(t, ok)
	assert.True(t, mMap.IsMut(), "m should be mut map[string]int")

	// MutAnyAndIface: a is mut any, w is mut Writer, r is Writer.
	fd = findFunc("MutAnyAndIface")
	require.Len(t, fd.Type.Params, 3)
	_, ok = fd.Type.Params[0].Type.(*MutTypeExpr)
	assert.True(t, ok, "a should be MutTypeExpr(any)")
	_, ok = fd.Type.Params[1].Type.(*MutTypeExpr)
	assert.True(t, ok, "w should be MutTypeExpr(Writer)")
	_, ok = fd.Type.Params[2].Type.(*MutTypeExpr)
	assert.False(t, ok, "r should not be MutTypeExpr")

	// ScopedCb: cb is scoped func(int) bool.
	fd = findFunc("ScopedCb")
	require.Len(t, fd.Type.Params, 1)
	cbFn, ok := fd.Type.Params[0].Type.(*FuncTypeExpr)
	require.True(t, ok)
	assert.True(t, cbFn.IsScoped(), "cb should be scoped func")

	// MultiParam: both a and b must be mut *Box.
	fd = findFunc("MultiParam")
	require.Len(t, fd.Type.Params, 2)
	assert.True(t, fd.Type.Params[0].Type.(*StarExpr).IsMut(), "a should be mut *Box")
	assert.True(t, fd.Type.Params[1].Type.(*StarExpr).IsMut(), "b should be mut *Box")

	// Variadic: w is mut ...string; ROVariadic: r is ...string.
	for name, prefix := range map[Name]string{"Variadic": "mut ...", "ROVariadic": "..."} {
		vx, ok := findFunc(name).Type.Params[0].Type.(*SliceTypeExpr)
		require.True(t, ok)
		assert.Equal(t, prefix+vx.Elt.String(), vx.String())
	}

	// AssertMut: a.(mut *Box) sets TypeAssertExpr.IsMut().
	fd = findFunc("AssertMut")
	require.Len(t, fd.Body, 2)
	assign, ok := fd.Body[0].(*AssignStmt)
	require.True(t, ok)
	ta, ok := assign.Rhs[0].(*TypeAssertExpr)
	require.True(t, ok)
	assert.True(t, ta.IsMut(), "a.(mut *Box) should be marked mut")
}

func TestInterrealmTypePredicates(t *testing.T) {
	t.Parallel()

	// Base types
	realmStruct := &DeclaredType{
		PkgPath: "gno.land/r/alice/vault",
		Name:    "Vault",
		Base: &StructType{
			PkgPath: "gno.land/r/alice/vault",
			Fields: []FieldType{
				{Name: "Bal", Type: IntType},
			},
		},
	}
	pkgStruct := &DeclaredType{
		PkgPath: "gno.land/p/demo/util",
		Name:    "Pair",
		Base: &StructType{
			PkgPath: "gno.land/p/demo/util",
			Fields: []FieldType{
				{Name: "A", Type: IntType},
			},
		},
	}
	// Defined type outside /r/alice/vault wrapping Vault's StructType (`type Evil vault.Vault`).
	evilDefined := &DeclaredType{
		PkgPath: "gno.land/r/eve/attack",
		Name:    "Evil",
		Base:    realmStruct.Base,
	}

	// 1. WithMut & ROProject & TypeID erasure.
	roPtr := &PointerType{Elt: realmStruct}
	mutPtr := WithMut(roPtr)
	assert.False(t, IsMutType(roPtr))
	assert.True(t, IsMutType(mutPtr))
	assert.Equal(t, roPtr.TypeID(), mutPtr.TypeID(), "mut must be erased from TypeID")

	proj := ROProject(mutPtr)
	assert.False(t, IsMutType(proj))
	assert.False(t, ContainsMutType(proj))

	// Deep ROProject through nested struct/slice/pointer.
	nested := &StructType{
		PkgPath: "gno.land/p/demo/util",
		Fields: []FieldType{
			{Name: "Items", Type: &SliceType{Elt: mutPtr, isMut: true}},
		},
	}
	assert.True(t, ContainsMutType(nested))
	projNested := ROProject(nested)
	assert.False(t, ContainsMutType(projNested))

	// 2. WithMut on DeclaredType preserves Canonical().
	mutIface := &DeclaredType{
		PkgPath: "io",
		Name:    "Writer",
		Base:    &InterfaceType{PkgPath: "io"},
	}
	mutIfaceClone := WithMut(mutIface).(*DeclaredType)
	assert.True(t, IsMutType(mutIfaceClone))
	assert.False(t, IsMutType(mutIface), "original DeclaredType must not be mutated")
	assert.Same(t, mutIface, mutIfaceClone.Canonical())

	// 3. IsScopedType & IsEscapableType.
	scopedFn := &FuncType{isScoped: true}
	plainFn := &FuncType{}
	crossingFn := &FuncType{Params: []FieldType{{Name: "cur", Type: gRealmType}}}

	assert.True(t, IsScopedType(gRealmType))
	assert.True(t, IsScopedType(scopedFn))
	assert.False(t, IsScopedType(plainFn))

	assert.False(t, IsEscapableType(gRealmType))
	assert.False(t, IsEscapableType(scopedFn))
	assert.False(t, IsEscapableType(&StructType{
		Fields: []FieldType{{Name: "cb", Type: scopedFn}},
	}))
	assert.True(t, IsEscapableType(plainFn))
	assert.True(t, IsEscapableType(crossingFn), "xfn is escapable despite cur param")

	// 4. R3 IsRealmPinned & ForeignRealmPinnedType.
	pinned, rpath := IsRealmPinned(realmStruct)
	assert.True(t, pinned)
	assert.Equal(t, "gno.land/r/alice/vault", rpath)

	pinned, rpath = IsRealmPinned(evilDefined)
	assert.True(t, pinned, "defined type over foreign realm struct must be realm-pinned")
	assert.Equal(t, "gno.land/r/alice/vault", rpath)

	pinned, _ = IsRealmPinned(pkgStruct)
	assert.False(t, pinned)

	pinned, _ = IsRealmPinned(roPtr)
	assert.False(t, pinned, "*R.Vault pointer is not value-pinned")

	foreign, rpath := ForeignRealmPinnedType(&SliceType{Elt: realmStruct}, "gno.land/r/bob/app")
	assert.True(t, foreign, "[]R.Vault from /r/bob/app is foreign realm-pinned")
	assert.Equal(t, "gno.land/r/alice/vault", rpath)

	foreign, _ = ForeignRealmPinnedType(&SliceType{Elt: realmStruct}, "gno.land/r/alice/vault")
	assert.False(t, foreign, "[]R.Vault inside /r/alice/vault is own realm")

	foreign, _ = ForeignRealmPinnedType(&SliceType{Elt: roPtr}, "gno.land/r/bob/app")
	assert.False(t, foreign, "[]*R.Vault from /r/bob/app is allowed")

	// 5. IsCrossableType.
	assert.True(t, IsCrossableType(roPtr, "gno.land/r/bob/app"))
	assert.False(t, IsCrossableType(mutPtr, "gno.land/r/bob/app"), "mut is not crossable")
	assert.False(t, IsCrossableType(scopedFn, "gno.land/r/bob/app"), "scoped func is not crossable")
	assert.False(t, IsCrossableType(realmStruct, "gno.land/r/bob/app"), "foreign realm struct by value is not crossable")
}

func TestInterrealmTypePreprocessAndTypeCheck(t *testing.T) {
	t.Parallel()

	src := `package demo

type Box struct {
	V int
}

type Writer interface {
	Write(b []byte) int
}

func Touch(p mut *Box, q *Box, s mut []int, m mut map[string]int, a mut any, w mut Writer, cb scoped func(int) bool) *Box {
	if p != nil {
		p.V = 1
	}
	if len(s) > 0 {
		s[0] = 2
	}
	if m != nil {
		m["k"] = 3
	}
	if cb != nil {
		_ = cb(1)
	}
	if b, ok := a.(mut *Box); ok {
		return b
	}
	return q
}
`
	st := NewStore(nil, nil, nil)
	m := NewMachineWithOptions(MachineOptions{
		PkgPath: "gno.land/p/demo/qualtest",
		Store:   st,
	})
	defer m.Release()

	fn := m.MustParseFileVersion("demo.gno", src, true)
	pn := NewPackageNode("demo", "gno.land/p/demo/qualtest", &FileSet{Files: []*FileNode{fn}})
	Preprocess(st, pn, fn)

	// Verify static FuncType preserves mut and scoped qualifiers.
	tTouch := pn.GetStaticTypeOf(nil, "Touch")
	require.NotNil(t, tTouch)
	ft, ok := tTouch.(*FuncType)
	require.True(t, ok, "Touch should have *FuncType, got %T", tTouch)
	require.Len(t, ft.Params, 7)

	assert.True(t, IsMutType(ft.Params[0].Type), "p should be mut *Box")
	assert.False(t, IsMutType(ft.Params[1].Type), "q should be ro *Box")
	assert.True(t, IsMutType(ft.Params[2].Type), "s should be mut []int")
	assert.True(t, IsMutType(ft.Params[3].Type), "m should be mut map[string]int")
	assert.True(t, IsMutType(ft.Params[4].Type), "a should be mut any")
	assert.True(t, IsMutType(ft.Params[5].Type), "w should be mut Writer")
	assert.True(t, IsScopedType(ft.Params[6].Type), "cb should be scoped func")
	assert.False(t, IsEscapableType(ft.Params[6].Type), "scoped func is non-escapable")
}

