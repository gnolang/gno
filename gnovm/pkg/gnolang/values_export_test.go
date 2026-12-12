package gnolang

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/stretchr/testify/require"
)

// helper: export + amino marshal. Unbounded (0): these are trusted, hand-built
// inputs; the size bound has its own tests in values_export_limit_test.go.
func exportAndMarshal(t *testing.T, tvs []TypedValue) []byte {
	t.Helper()
	exported, err := ExportValues(tvs, 0)
	require.NoError(t, err)
	bz, err := amino.MarshalJSON(exported)
	require.NoError(t, err)
	return bz
}

// helper: unbounded ExportObject for trusted test inputs.
func exportObjectUnbounded(t *testing.T, obj Object) Value {
	t.Helper()
	exported, err := ExportObject(obj, 0)
	require.NoError(t, err)
	return exported
}

func TestExportValuesPrimitive(t *testing.T) {
	cases := []struct {
		ValueRep string
	}{
		{"true"},
		{"false"},
		{"int(42)"},
		{"int8(42)"},
		{"int16(42)"},
		{"int32(42)"},
		{"int64(42)"},
		{"uint(42)"},
		{"uint8(42)"},
		{"uint16(42)"},
		{"uint32(42)"},
		{"uint64(42)"},
		{`"hello world"`},
		{`'A'`},
	}

	for _, tc := range cases {
		t.Run(tc.ValueRep, func(t *testing.T) {
			m := NewMachine("testdata", nil)
			defer m.Release()

			nn := m.MustParseFile("testdata.gno",
				fmt.Sprintf(`package testdata; var Value = %s`, tc.ValueRep))
			m.RunFiles(nn)
			m.RunDeclaration(ImportD("testdata", "testdata"))

			tps := m.Eval(Sel(Nx("testdata"), "Value"))
			require.Len(t, tps, 1)

			bz := exportAndMarshal(t, tps)
			t.Logf("Output: %s", string(bz))

			// Should be valid JSON array with one element
			var result []json.RawMessage
			require.NoError(t, json.Unmarshal(bz, &result))
			require.Len(t, result, 1)
		})
	}
}

func TestExportValuesByteSlice(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata; var Value = []byte("AB")`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "Value"))
	require.Len(t, tps, 1)

	bz := exportAndMarshal(t, tps)
	t.Logf("Byte slice output: %s", string(bz))

	var result []json.RawMessage
	require.NoError(t, json.Unmarshal(bz, &result))
	require.Len(t, result, 1)
	require.Contains(t, string(result[0]), "SliceValue")
}

func TestExportValuesByteArray(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata; var Value = [2]byte{0x41, 0x42}`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "Value"))
	require.Len(t, tps, 1)

	bz := exportAndMarshal(t, tps)
	t.Logf("Byte array output: %s", string(bz))

	var result []json.RawMessage
	require.NoError(t, json.Unmarshal(bz, &result))
	require.Len(t, result, 1)
	require.Contains(t, string(result[0]), "ArrayValue")
}

func TestExportValuesStruct(t *testing.T) {
	const StructsFile = `
package testdata

type E struct { S string }

func (e *E) String() string { return e.S }
`
	t.Run("null pointer", func(t *testing.T) {
		m := NewMachine("testdata", nil)
		defer m.Release()

		nn := m.MustParseFile("struct.gno", StructsFile)
		m.RunFiles(nn)
		nn = m.MustParseFile("testdata.gno", `package testdata; var Value *E = nil`)
		m.RunFiles(nn)
		m.RunDeclaration(ImportD("testdata", "testdata"))

		tps := m.Eval(Sel(Nx("testdata"), "Value"))
		require.Len(t, tps, 1)

		bz := exportAndMarshal(t, tps)
		t.Logf("Null pointer output: %s", string(bz))

		var result []json.RawMessage
		require.NoError(t, json.Unmarshal(bz, &result))
		require.Len(t, result, 1)
		// Amino omits V when nil, so just verify it doesn't contain a value
		require.NotContains(t, string(result[0]), `"V":{"@type":`)
	})

	t.Run("struct value", func(t *testing.T) {
		m := NewMachine("testdata", nil)
		defer m.Release()

		const value = "Hello World"

		nn := m.MustParseFile("struct.gno", StructsFile)
		m.RunFiles(nn)
		nn = m.MustParseFile("testdata.gno",
			fmt.Sprintf(`package testdata; var Value = E{%q}`, value))
		m.RunFiles(nn)
		m.RunDeclaration(ImportD("testdata", "testdata"))

		tps := m.Eval(Sel(Nx("testdata"), "Value"))
		require.Len(t, tps, 1)

		bz := exportAndMarshal(t, tps)
		t.Logf("Struct value output: %s", string(bz))

		var result []json.RawMessage
		require.NoError(t, json.Unmarshal(bz, &result))
		require.Len(t, result, 1)
		// Should contain StructValue with the string value
		require.Contains(t, string(result[0]), "StructValue")
		require.Contains(t, string(result[0]), value)
	})

	t.Run("struct pointer", func(t *testing.T) {
		m := NewMachine("testdata", nil)
		defer m.Release()

		const value = "Hello World"

		nn := m.MustParseFile("struct.gno", StructsFile)
		m.RunFiles(nn)
		nn = m.MustParseFile("testdata.gno",
			fmt.Sprintf(`package testdata; var Value = &E{%q}`, value))
		m.RunFiles(nn)
		m.RunDeclaration(ImportD("testdata", "testdata"))

		tps := m.Eval(Sel(Nx("testdata"), "Value"))
		require.Len(t, tps, 1)

		bz := exportAndMarshal(t, tps)
		t.Logf("Struct pointer output: %s", string(bz))

		var result []json.RawMessage
		require.NoError(t, json.Unmarshal(bz, &result))
		require.Len(t, result, 1)
		require.Contains(t, string(result[0]), "PointerValue")
	})
}

func TestExportValuesMap(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
var Value = map[string]int{"a": 1, "b": 2}
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "Value"))
	require.Len(t, tps, 1)

	bz := exportAndMarshal(t, tps)
	t.Logf("Map output: %s", string(bz))

	var result []json.RawMessage
	require.NoError(t, json.Unmarshal(bz, &result))
	require.Len(t, result, 1)
	require.Contains(t, string(result[0]), "MapValue")
}

func TestExportValuesFunc(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
func myFunc(x int) int { return x + 1 }
var Value = myFunc
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "Value"))
	require.Len(t, tps, 1)

	bz := exportAndMarshal(t, tps)
	t.Logf("Func output: %s", string(bz))

	var result []json.RawMessage
	require.NoError(t, json.Unmarshal(bz, &result))
	require.Len(t, result, 1)
	require.Contains(t, string(result[0]), "FuncValue")
}

func TestExportValuesInterface(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
type Stringer interface { String() string }
type MyStr struct { S string }
func (ms MyStr) String() string { return ms.S }
var Value Stringer = MyStr{S: "hello"}
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "Value"))
	require.Len(t, tps, 1)

	bz := exportAndMarshal(t, tps)
	t.Logf("Interface output: %s", string(bz))

	var result []json.RawMessage
	require.NoError(t, json.Unmarshal(bz, &result))
	require.Len(t, result, 1)
	require.Contains(t, string(result[0]), "hello")
}

func TestExportValuesIntSlice(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
var Value = []int{10, 20, 30}
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "Value"))
	require.Len(t, tps, 1)

	bz := exportAndMarshal(t, tps)
	t.Logf("Int slice output: %s", string(bz))

	var result []json.RawMessage
	require.NoError(t, json.Unmarshal(bz, &result))
	require.Len(t, result, 1)
	require.Contains(t, string(result[0]), "SliceValue")
	require.Contains(t, string(result[0]), "ArrayValue")
}

func TestExportValuesMultiReturn(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
func Multi() (string, int, bool) { return "hi", 99, true }
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Call(Sel(Nx("testdata"), "Multi")))
	require.Len(t, tps, 3)

	bz := exportAndMarshal(t, tps)
	t.Logf("Multi return output: %s", string(bz))

	var result []json.RawMessage
	require.NoError(t, json.Unmarshal(bz, &result))
	require.Len(t, result, 3)
	require.Contains(t, string(result[0]), "hi")
}

func TestExportValuesListArray(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
var Value = [3]int{1, 2, 3}
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "Value"))
	require.Len(t, tps, 1)

	bz := exportAndMarshal(t, tps)
	t.Logf("List array output: %s", string(bz))

	var result []json.RawMessage
	require.NoError(t, json.Unmarshal(bz, &result))
	require.Len(t, result, 1)
	require.Contains(t, string(result[0]), "ArrayValue")
}

func TestExportObjectStruct(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
type Item struct { Name string; Count int }
var Value = &Item{Name: "widget", Count: 5}
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "Value"))
	require.Len(t, tps, 1)

	// Get the underlying struct object
	pv, ok := tps[0].V.(PointerValue)
	require.True(t, ok)
	obj, ok := pv.Base.(Object)
	require.True(t, ok)

	// ExportObject should expand it inline
	exported := exportObjectUnbounded(t, obj)
	require.NotNil(t, exported)

	bz, err := amino.MarshalJSONAny(exported)
	require.NoError(t, err)
	t.Logf("ExportObject output: %s", string(bz))

	require.Contains(t, string(bz), "StructValue")
	require.Contains(t, string(bz), "widget")
}

func TestExportValuesHeapItem(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
func makeHeap() func() int {
	x := 10
	return func() int {
		x++
		return x
	}
}
var Value = makeHeap()
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "Value"))
	require.Len(t, tps, 1)

	bz := exportAndMarshal(t, tps)
	t.Logf("Heap item output: %s", string(bz))

	var result []json.RawMessage
	require.NoError(t, json.Unmarshal(bz, &result))
	require.Len(t, result, 1)
	require.Contains(t, string(result[0]), "FuncValue")
}

func TestExportValuesBoundMethod(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
type Counter struct { N int }
func (c *Counter) Inc() { c.N++ }
var c = &Counter{N: 5}
var Value = c.Inc
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "Value"))
	require.Len(t, tps, 1)

	bz := exportAndMarshal(t, tps)
	t.Logf("Bound method output: %s", string(bz))

	var result []json.RawMessage
	require.NoError(t, json.Unmarshal(bz, &result))
	require.Len(t, result, 1)
	require.Contains(t, string(result[0]), "BoundMethodValue")
}

func TestExportValuesDeclaredType(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
type MyInt int
func (mi MyInt) Double() MyInt { return mi * 2 }
var Value = MyInt(7)
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "Value"))
	require.Len(t, tps, 1)

	bz := exportAndMarshal(t, tps)
	t.Logf("Declared type output: %s", string(bz))

	var result []json.RawMessage
	require.NoError(t, json.Unmarshal(bz, &result))
	require.Len(t, result, 1)
	// DeclaredType should be exported as RefType
	require.Contains(t, string(result[0]), "RefType")
}

func TestExportValuesRecursiveStruct(t *testing.T) {
	const RecursiveValueFile = `
package testdata
type Recursive struct {
        MyString string
	Nested *Recursive
}
var RecursiveStruct = &Recursive{ MyString: "Hello World" }
func init() {
	RecursiveStruct.Nested = RecursiveStruct
}
`
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", RecursiveValueFile)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "RecursiveStruct"))
	require.Len(t, tps, 1)

	bz := exportAndMarshal(t, tps)
	t.Logf("Recursive struct output: %s", string(bz))

	// Should be valid JSON and handle cycles via ExportRefValue
	var result []json.RawMessage
	require.NoError(t, json.Unmarshal(bz, &result))
	require.Len(t, result, 1)

	// Should contain StructValue and ExportRefValue (for the cycle)
	require.Contains(t, string(result[0]), "StructValue")
	require.Contains(t, string(result[0]), "ExportRefValue")
}

// TestExportValuesSharedIfaceElement pins that two copies of an array of
// interfaces, whose element ArrayValue.Copy shares in memory, both export the
// element inline: they are distinct Go values, not a back-reference.
func TestExportValuesSharedIfaceElement(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
func Pair() [2]any {
	a := [1]any{[2]int{1, 2}}
	return [2]any{a, a}
}
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Call(Sel(Nx("testdata"), "Pair")))
	require.Len(t, tps, 1)
	pair := tps[0].V.(*ArrayValue)
	require.Same(t,
		pair.List[0].V.(*ArrayValue).List[0].V,
		pair.List[1].V.(*ArrayValue).List[0].V,
		"expected the element to be shared between the two copies")

	bz := string(exportAndMarshal(t, tps))
	require.NotContains(t, bz, "ExportRefValue")
	require.Equal(t, 2, strings.Count(bz, `"N":"AgAAAAAAAAA="`), bz)
}

// TestExportValuesReexpandKeepsFirstID pins that re-expanding an array held by
// value does not renumber it: a slice of it names its first expansion before
// and after the re-expansion (ADR-002: "the ID assigned on first visit").
func TestExportValuesReexpandKeepsFirstID(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
func F() ([2]int, []int, [2]int, []int) {
	var a [2]int
	s := a[:]
	return a, s, a, s
}
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Call(Sel(Nx("testdata"), "F")))
	require.Len(t, tps, 4)

	bz := string(exportAndMarshal(t, tps))
	require.Equal(t, 2, strings.Count(bz, `"ObjectID":":1"`), bz)
	require.NotContains(t, bz, `"ObjectID":":2"`, bz)
}

// TestExportValuesPointerFirstKeepsRef pins that a struct first emitted as a
// pointer's base is still a back-reference where it is later held by value:
// only arrays and structs first expanded by value are expanded again.
func TestExportValuesPointerFirstKeepsRef(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
type S struct{ F int }
type W struct {
	P *int
	S S
}
func Make() *W {
	w := &W{}
	w.P = &w.S.F
	return w
}
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Call(Sel(Nx("testdata"), "Make")))
	require.Len(t, tps, 1)

	bz := string(exportAndMarshal(t, tps))
	require.Contains(t, bz, "ExportRefValue", bz)
}

// TestExportCopyTypeWithRefs_InterfaceType exercises the *InterfaceType case
// in exportCopyTypeWithRefs by constructing a raw InterfaceType (not wrapped
// in a DeclaredType) and exporting it.
func TestExportCopyTypeWithRefs_InterfaceType(t *testing.T) {
	seen := newExportSeen()
	iface := &InterfaceType{
		PkgPath: "test",
		Methods: []FieldType{
			{Name: "Foo", Type: IntType},
		},
		Generic: "bar",
	}
	copied := exportCopyTypeWithRefs(iface, seen, nil)
	ct, ok := copied.(*InterfaceType)
	require.True(t, ok, "expected *InterfaceType, got %T", copied)
	require.Equal(t, "test", ct.PkgPath)
	require.Equal(t, Name("bar"), ct.Generic)
	require.Len(t, ct.Methods, 1)
	require.Equal(t, Name("Foo"), ct.Methods[0].Name)
}

// TestExportCopyTypeWithRefs_ChanType exercises the *ChanType case
// in exportCopyTypeWithRefs.
func TestExportCopyTypeWithRefs_ChanType(t *testing.T) {
	seen := newExportSeen()
	ch := &ChanType{
		Dir: SEND | RECV,
		Elt: IntType,
	}
	copied := exportCopyTypeWithRefs(ch, seen, nil)
	ct, ok := copied.(*ChanType)
	require.True(t, ok, "expected *ChanType, got %T", copied)
	require.Equal(t, SEND|RECV, ct.Dir)
	require.Equal(t, IntType, ct.Elt)
}

// TestExportCopyTypeWithRefs_tupleType exercises the *tupleType case
// in exportCopyTypeWithRefs.
func TestExportCopyTypeWithRefs_tupleType(t *testing.T) {
	seen := newExportSeen()
	tt := &tupleType{
		Elts: []Type{
			StringType,
			IntType,
			BoolType,
		},
	}
	copied := exportCopyTypeWithRefs(tt, seen, nil)
	ct, ok := copied.(*tupleType)
	require.True(t, ok, "expected *tupleType, got %T", copied)
	require.Len(t, ct.Elts, 3)
	require.Equal(t, StringType, ct.Elts[0])
	require.Equal(t, IntType, ct.Elts[1])
	require.Equal(t, BoolType, ct.Elts[2])
}

// TestExportCopyValue_BigintValueNilV exercises the BigintValue case in
// exportCopyValue when V is nil (zero-value BigintValue).
func TestExportCopyValue_BigintValueNilV(t *testing.T) {
	seen := newExportSeen()
	biv := BigintValue{V: nil}
	copied := exportCopyValue(biv, seen, nil)
	cb, ok := copied.(BigintValue)
	require.True(t, ok, "expected BigintValue, got %T", copied)
	require.Nil(t, cb.V)
}

// TestExportObjectToValue_Block exercises the *Block case in
// exportCopyValue when called via ExportObject. We get a real Block
// by extracting the closure's capture which contains a HeapItemValue
// pointing to a Block through the parent chain.
func TestExportObjectToValue_Block(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
func makeClosure() func() int {
	x := 99
	return func() int { return x }
}
var Value = makeClosure()
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "Value"))
	require.Len(t, tps, 1)

	// The FuncValue is a closure; walk its captures to find a Block.
	fv, ok := tps[0].V.(*FuncValue)
	require.True(t, ok, "expected *FuncValue, got %T", tps[0].V)

	// Find a *Block in the value tree: check Captures and Parent
	var block *Block
	if fv.Parent != nil {
		if b, ok := fv.Parent.(*Block); ok {
			block = b
		}
	}
	for _, cap := range fv.Captures {
		if hiv, ok := cap.V.(*HeapItemValue); ok {
			if b, ok := hiv.Value.V.(*Block); ok {
				block = b
			}
		}
	}
	// If we still don't have a block, get the package block
	if block == nil {
		// Use the machine's package block instead
		pkg := m.Package
		require.NotNil(t, pkg)
		block = pkg.GetBlock(m.Store)
	}
	require.NotNil(t, block, "could not find a *Block to test")

	exported := exportObjectUnbounded(t, block)
	require.NotNil(t, exported)
	eb, ok := exported.(*Block)
	require.True(t, ok, "expected *Block, got %T", exported)
	require.NotEmpty(t, eb.Values)
}

// TestExportObjectToValue_Nil exercises the nil case in exportObjectToValue.
func TestExportObjectToValue_Nil(t *testing.T) {
	exported := exportObjectUnbounded(t, nil)
	require.Nil(t, exported)
}

// TestExportValuesTypeValueDeclaredTypeIsRef exercises the TypeValue case
// in exportCopyValue where the inner cv.Type is a *DeclaredType. Before
// commit 48b11a2, the TypeValue branch called exportCopyTypeWithRefs,
// which inlined the full DeclaredType (Base, Methods, PkgPath, Name).
// After the switch to exportRefOrCopyType, it collapses to a compact
// RefType{ID: "pkg.Name"} — matching how field-position types are
// already handled.
//
// This test asserts the post-change shape: the exported JSON must
// reference the declared type by its TypeID, not inline its definition.
func TestExportValuesTypeValueDeclaredTypeIsRef(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	// Declare a struct type in the package, then reference the TYPE
	// itself (not an instance) via a package-level TypeValue binding.
	nn := m.MustParseFile("testdata.gno", `package testdata
type MyT struct {
	X int
	Y string
}
// Value is a type-as-value: its TypedValue has T=*TypeType and
// V=TypeValue{Type: *DeclaredType}. This exercises the TypeValue
// branch of exportCopyValue.
var Value = MyT{}
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	// Evaluate the TYPE expression "testdata.MyT" (not ".Value"), which
	// yields a TypedValue{T: *TypeType, V: TypeValue{Type: MyT_decl}}.
	tps := m.Eval(Sel(Nx("testdata"), "MyT"))
	require.Len(t, tps, 1)
	require.Equal(t, TypeKind, tps[0].T.Kind(),
		"expected a TypeValue, got T.Kind()=%v", tps[0].T.Kind())

	bz := exportAndMarshal(t, tps)
	out := string(bz)
	t.Logf("TypeValue-of-DeclaredType export: %s", out)

	// POST-CHANGE expectation: the inner Type is a RefType referencing
	// MyT's TypeID, NOT an inlined DeclaredType.
	require.Contains(t, out, `"@type":"/gno.RefType"`,
		"TypeValue-held DeclaredType must be emitted as RefType")
	require.Contains(t, out, `"ID":"testdata.MyT"`,
		"RefType must carry the declared type's TypeID")

	// Must NOT inline the DeclaredType's definition. Before the change,
	// the output contained the full *DeclaredType shape — Base, Methods,
	// PkgPath, and Name as separate JSON fields.
	require.NotContains(t, out, `"@type":"/gno.DeclaredType"`,
		"TypeValue-held DeclaredType must NOT be inlined")
	require.NotContains(t, out, `"@type":"/gno.StructType"`,
		"the struct Base must NOT appear inline under the TypeValue")
}

// TestExportValuesTypeValueAnonymousStructIsInline documents that
// anonymous composite types at a TypeValue position still serialize
// inline — they have no TypeID to reference via qtype_json. Only
// *DeclaredType collapses; structural types retain their full shape.
//
// This is not a change introduced by commit 48b11a2 — anonymous types
// have always been inlined, because exportRefOrCopyType only
// short-circuits *DeclaredType. The test pins the invariant so future
// refactors don't accidentally break the "alias-to-anonymous expands
// inline" semantics that clients rely on (no qtype_json available).
func TestExportValuesTypeValueAnonymousStructIsInline(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	// `type T = struct{...}` is an alias to an anonymous struct; no
	// DeclaredType is created.
	nn := m.MustParseFile("testdata.gno", `package testdata
type T = struct {
	X int
	Y string
}
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "T"))
	require.Len(t, tps, 1)
	require.Equal(t, TypeKind, tps[0].T.Kind())

	bz := exportAndMarshal(t, tps)
	out := string(bz)
	t.Logf("anonymous-struct TypeValue: %s", out)

	require.Contains(t, out, `"@type":"/gno.StructType"`,
		"anonymous struct must be inlined — no TypeID to reference")
	require.Contains(t, out, `"Name":"X"`,
		"field names must appear in the inline form")
	// The outer TypeValue must not collapse to a RefType — only
	// *DeclaredType has a TypeID.
	require.NotContains(t, out, `"@type":"/gno.RefType"`,
		"anonymous types must NOT appear as RefType")
}

// TestExportValuesAnonymousStructNestedDeclaredIsRef shows the hybrid
// rule: an anonymous struct's shell stays inline, but any DeclaredType
// referenced from inside its fields still collapses to RefType at
// Layer 1 (via exportCopyFieldsWithRefs -> exportRefOrCopyType).
func TestExportValuesAnonymousStructNestedDeclaredIsRef(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
type A struct { X int }
type B = struct {
	Field A
}
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "B"))
	require.Len(t, tps, 1)
	require.Equal(t, TypeKind, tps[0].T.Kind())

	bz := exportAndMarshal(t, tps)
	out := string(bz)
	t.Logf("anonymous-struct-nesting-declared: %s", out)

	// The B shell is an inline StructType (anonymous, no TypeID).
	require.Contains(t, out, `"@type":"/gno.StructType"`,
		"anonymous struct shell must be inlined")
	// Inner Field's Type references A by its TypeID — A is a
	// DeclaredType, so Layer 1 collapses it even inside an
	// anonymous parent.
	require.Contains(t, out, `"@type":"/gno.RefType"`,
		"nested DeclaredType must still collapse to RefType")
	require.Contains(t, out, `"ID":"testdata.A"`,
		"nested RefType must carry A's TypeID")
	// A's inline StructType body must NOT appear — it's only reached
	// via RefType lookup.
	require.NotContains(t, out, `"Name":"X"`,
		"A's field names must not be inlined under B")
}

// TestExportValuesTypeValueUverseAliasIsRef mirrors the test above for
// uverse aliases (e.g. `type MyErr = error`). This is exactly the B1
// divergence the review caught — under the old export path, aliasing
// a uverse type and returning it via qeval_json inlined the full
// uverse.error interface (~500 bytes of Methods/Base). After the fix,
// it collapses to a ~30-byte RefType reference.
func TestExportValuesTypeValueUverseAliasIsRef(t *testing.T) {
	m := NewMachine("testdata", nil)
	defer m.Release()

	nn := m.MustParseFile("testdata.gno", `package testdata
type MyErr = error
`)
	m.RunFiles(nn)
	m.RunDeclaration(ImportD("testdata", "testdata"))

	tps := m.Eval(Sel(Nx("testdata"), "MyErr"))
	require.Len(t, tps, 1)
	require.Equal(t, TypeKind, tps[0].T.Kind())

	bz := exportAndMarshal(t, tps)
	out := string(bz)
	t.Logf("uverse-alias TypeValue export: %s", out)

	// The alias resolves to gErrorType, whose TypeID is ".uverse.error".
	require.Contains(t, out, `"ID":".uverse.error"`,
		"uverse alias must collapse to RefType{ID: .uverse.error}")

	// And must NOT inline the error interface definition.
	require.NotContains(t, out, `"@type":"/gno.InterfaceType"`,
		"uverse error's InterfaceType must NOT be inlined")
	require.NotContains(t, out, `"Name":"Error"`,
		"error's method set must NOT be inlined under the TypeValue")
}

func TestJSONStringLen(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
	}{
		{"empty", ""},
		{"ASCII", "hello / world\x7f"},
		{"HTML", "<>&"},
		{"short escapes", "\"\\\b\f\n\r\t"},
		{"control bytes", "\x00\x01\x02\x03\x04\x05\x06\x07\x0b\x0e\x0f\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f"},
		{"invalid UTF-8", "\xff\xc0\xaf\xe2\x82x\xed\xa0\x80"},
		{"separators", "\u2028\u2029"},
		{"multibyte", "한글é日本語😀�"},
		{"mixed", "a<\n한\xff\u2028z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := json.Marshal(tc.text)
			require.NoError(t, err)
			require.Equal(t, int64(len(encoded)), jsonStringLen(tc.text))
		})
	}
}

func TestExportChargesSourcePkgPath(t *testing.T) {
	est := func(name string) int64 {
		pkgPath := "gno.land/r/test/" + name
		m := NewMachine(pkgPath, nil)
		defer m.Release()
		m.RunFiles(m.MustParseFile("a.gno", "package "+name+"\n\nfunc F() func() { return func() {} }\n"))
		m.RunDeclaration(ImportD(name, pkgPath))
		tvs := m.Eval(Call(Sel(Nx(name), "F")))
		lim := &exportLimiter{max: 1 << 62, maxDepth: maxExportDepth}
		for _, tv := range tvs {
			exportValue(tv, map[Object]int{}, lim)
		}
		return lim.size
	}
	short, long := "p", strings.Repeat("p", 200)
	// FuncValue.PkgPath and Source.Location.PkgPath are both emitted.
	require.GreaterOrEqual(t, est(long)-est(short), int64(2*(len(long)-len(short))))
}

func TestExportChargesBlockSourceLocation(t *testing.T) {
	est := func(fname string) int64 {
		m := NewMachine("testdata", nil)
		defer m.Release()
		m.RunFiles(m.MustParseFile(fname, "package testdata\n\nfunc F() {}\n"))
		m.RunDeclaration(ImportD("testdata", "testdata"))
		tvs := m.Eval(Sel(Nx("testdata"), "F"))
		_, ok := tvs[0].V.(*FuncValue).Parent.(*Block)
		require.True(t, ok)
		lim := &exportLimiter{max: 1 << 62, maxDepth: maxExportDepth}
		exportValue(tvs[0], map[Object]int{}, lim)
		return lim.size
	}
	short, long := "a.gno", strings.Repeat("a", 200)+".gno"
	// FuncValue.FileName, its Source.Location.File, and the unreal parent
	// Block's Source.Location.File are all emitted.
	require.GreaterOrEqual(t, est(long)-est(short), int64(3*(len(long)-len(short))))
}

// A closure emits its ObjectInfo, its field names and a RefNode around its
// source location. Charging only the strings let a slice of closures pass the
// budget at a third of its JSON size.
func TestExportEstimateCoversClosures(t *testing.T) {
	src := "package funcsrc\n\nfunc MakeFns(n int) []func() {\n\tfns := make([]func(), n)\n\tfor i := range fns {\n\t\tfns[i] = func() {}\n\t}\n\treturn fns\n}\n"
	for _, fname := range []string{"realm.gno", strings.Repeat("a", 250) + ".gno"} {
		m := NewMachine("gno.land/r/test/funcsrc", nil)
		m.RunFiles(m.MustParseFile(fname, src))
		m.RunDeclaration(ImportD("funcsrc", "gno.land/r/test/funcsrc"))
		tvs := m.Eval(Call(Sel(Nx("funcsrc"), "MakeFns"), 1000))
		lim := &exportLimiter{max: 1 << 62, maxDepth: maxExportDepth}
		exported := make([]TypedValue, len(tvs))
		for i, tv := range tvs {
			exported[i] = exportValue(tv, map[Object]int{}, lim)
		}
		bz, err := amino.MarshalJSON(exported)
		require.NoError(t, err)
		require.GreaterOrEqual(t, lim.size, int64(len(bz)), "file name %q", fname)
		m.Release()
	}
}
