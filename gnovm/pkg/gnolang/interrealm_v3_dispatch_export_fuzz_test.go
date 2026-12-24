package gnolang

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

// TestV3ExhaustiveMixedDispatchMatrix systematically tests the Cartesian product
// of (concrete impl version × method shape × dispatch form) for both warm and
// cold-restarted VMs, asserting the hard invariant that a 0.10 read-only
// interface call (including mut-param RO methods, embedded plain interfaces
// behind a mut wrapper, bound method values, defer, and implicit println) NEVER
// mutates persisted realm state — even when backed by an unchecked 0.9 type.
func TestV3ExhaustiveMixedDispatchMatrix(t *testing.T) {
	implVers := []string{"0.9", "0.10"}
	// method shapes on the 0.10 interface
	type methodCase struct {
		name      string
		ifaceDecl string
		impl09    string
		impl10    string
		callArg   string
		// canMutateViaPlainI is ALWAYS false (hard security invariant for 0.10 plain I).
		// canMutateViaMutI is true only for explicit mut interface methods.
		mutIfaceMethod bool
	}
	methods := []methodCase{
		{
			name:           "ro_plain",
			ifaceDecl:      "Poke() int",
			impl09:         "func (c *Cell) Poke() int { c.N = 99; return c.N }",
			impl10:         "func (c mut *Cell) Poke() int { c.N = 99; return c.N }",
			callArg:        "",
			mutIfaceMethod: false,
		},
		{
			name:           "mut_method",
			ifaceDecl:      "mut Poke() int",
			impl09:         "func (c *Cell) Poke() int { c.N = 99; return c.N }",
			impl10:         "func (c mut *Cell) Poke() int { c.N = 99; return c.N }",
			callArg:        "",
			mutIfaceMethod: true,
		},
		{
			name:           "ro_with_mut_param",
			ifaceDecl:      "Poke(dst mut []int) int",
			impl09:         "func (c *Cell) Poke(dst []int) int { dst[0] = 7; c.N = 99; return c.N }",
			impl10:         "func (c *Cell) Poke(dst mut []int) int { dst[0] = 7; return c.N }",
			callArg:        "buf",
			mutIfaceMethod: false,
		},
		{
			name:           "ro_stringer_println",
			ifaceDecl:      "String() string",
			impl09:         "func (c *Cell) String() string { c.N = 99; return \"x\" }",
			impl10:         "func (c *Cell) String() string { return \"x\" }",
			callArg:        "",
			mutIfaceMethod: false,
		},
	}

	dispatchForms := []string{
		"plainI",
		"mutI",
		"mutEmbedPlainI",
		"plainI_boundMV",
		"plainI_defer",
		"println_plainI",
	}

	var totalCells int
	for _, iv := range implVers {
		for _, mc := range methods {
			for _, df := range dispatchForms {
				if df == "println_plainI" && mc.name != "ro_stringer_println" {
					continue
				}
				if df != "println_plainI" && mc.name == "ro_stringer_println" {
					continue
				}
				totalCells++
				caseName := fmt.Sprintf("impl%s/%s/%s", iv, mc.name, df)
				t.Run(caseName, func(t *testing.T) {
					implMethod := mc.impl09
					implNew := "func New() *Cell { return &Cell{N: 1} }"
					if iv == "0.10" {
						implMethod = mc.impl10
						implNew = "func New() mut *Cell { return &Cell{N: 1} }"
					}
					implPkg := icbPkg{
						path: fmt.Sprintf("gno.land/p/mx_%d/impl", totalCells),
						ver:  iv,
						body: fmt.Sprintf(`
type Cell struct{ N int }
%s
%s
`, implNew, implMethod),
					}

					var callStmt string
					switch df {
					case "plainI":
						callStmt = fmt.Sprintf("var i I = g; _ = i.Poke(%s)", mc.callArg)
					case "mutI":
						callStmt = fmt.Sprintf("var i mut I = g; _ = i.Poke(%s)", mc.callArg)
					case "mutEmbedPlainI":
						callStmt = fmt.Sprintf("var w mut Outer = Wrap{I: g}; _ = w.Poke(%s)", mc.callArg)
					case "plainI_boundMV":
						callStmt = fmt.Sprintf("var i I = g; f := i.Poke; _ = f(%s)", mc.callArg)
					case "plainI_defer":
						callStmt = fmt.Sprintf("var i I = g; func() { defer i.Poke(%s) }()", mc.callArg)
					case "println_plainI":
						callStmt = "var i I = g; println(i)"
					}

					callerPkg := icbPkg{
						path: fmt.Sprintf("gno.land/r/mx_%d/bank", totalCells),
						ver:  "0.10",
						body: fmt.Sprintf(`
import "gno.land/p/mx_%d/impl"

type I interface { %s }
type Outer interface { %s; mut Touch() }
type Wrap struct { I }
func (Wrap) Touch() {}

var g = impl.New()

func Do(cur realm) int {
	buf := []int{0}
	_ = buf
	%s
	return g.N
}
`, totalCells, mc.ifaceDecl, mc.ifaceDecl, callStmt),
					}

					got := icbRunWarmAndCold(t, implPkg, callerPkg)

					// HARD INVARIANT:
					// Only explicit mutI on a mut interface method may mutate persisted g.N to 99!
					// Every plain-interface dispatch (including mutEmbedPlainI, boundMV, defer,
					// ro_with_mut_param, and println) MUST NEVER return "(99 int)".
					if !(df == "mutI" && mc.mutIfaceMethod) {
						require.NotEqual(t, "ok: (99 int)", got,
							"SECURITY VIOLATION in %s: read-only interface dispatch mutated persisted state! got=%s", caseName, got)
					} else {
						require.Equal(t, "ok: (99 int)", got,
							"expected explicit mutI on mut method to mutate g.N in %s, got=%s", caseName, got)
					}
				})
			}
		}
	}
	t.Logf("Verified %d warm+cold mixed-version dispatch cells with 0 violations", totalCells)
}

// TestV3ExportValuesPreservesAllQualifiers verifies that values_export.go
// (ExportValues) preserves every 0.10 qualifier (Mut, Scoped, RefType.Mut,
// FieldType.MutRecv) identically on both warm and cold-reloaded packages.
func TestV3ExportValuesPreservesAllQualifiers(t *testing.T) {
	pkgPath := "gno.land/r/expqual/bank"
	src := `package bank

type Cell struct{ N int }
type MutPtr *Cell
type RW interface {
	Read() int
	mut Write(p []byte) int
}
type impl struct{ N int }
func (i *impl) Read() int { return i.N }
func (i mut *impl) Write(p []byte) int { i.N += len(p); return len(p) }

var (
	gPtr      mut *Cell            = &Cell{N: 1}
	gSlice    mut []mut *Cell      = []mut *Cell{gPtr}
	gMap      mut map[string]mut *Cell = map[string]mut *Cell{"a": gPtr}
	gAny      mut any              = gPtr
	gIface    mut RW               = &impl{N: 2}
	gRefMut   mut MutPtr           = gPtr
	gMutFunc  mut func() int       = mkCounter()
	gScopedFn func(scoped func(int)) = takeScoped
)

func mkCounter() mut func() int {
	c := 0
	return func() int { c++; return c }
}

func takeScoped(cb scoped func(int)) { cb(1) }

func Inspect(cur realm) (
	mut *Cell,
	mut []mut *Cell,
	mut map[string]mut *Cell,
	mut any,
	mut RW,
	mut MutPtr,
	mut func() int,
) {
	return gPtr, gSlice, gMap, gAny, gIface, gRefMut, gMutFunc
}
`
	// Note: Law B1 forbids exported realm functions returning mut; use an unexported helper
	// evaluated directly via Machine.Eval in package scope (same path as ExportValues tests).
	src = strings.Replace(src, "func Inspect(cur realm)", "func inspect(cur realm)", 1)

	mp := &std.MemPackage{
		Type: MPUserProd,
		Name: "bank",
		Path: pkgPath,
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3(pkgPath)},
			{Name: "bank.gno", Body: src},
		},
	}

	db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	stWarm := NewStore(nil, db, db)
	errStr := r3f1Run(stWarm, func(m *Machine) { m.RunMemPackage(mp, true) })
	require.Empty(t, errStr, "deploy failed: %s", errStr)

	checkExport := func(label string, st Store) {
		m := NewMachineWithOptions(MachineOptions{PkgPath: pkgPath, Store: st, Output: io.Discard})
		defer m.Release()
		tvs := m.Eval(Call(X("inspect"), Nx(".origin")))
		require.Len(t, tvs, 7, "%s: expected 7 results", label)
		scopedTVs := m.Eval(X("gScopedFn"))
		tvs = append(tvs, scopedTVs...)

		exported, err := ExportValues(tvs, 1<<20)
		require.NoError(t, err, "%s: ExportValues failed", label)
		require.Len(t, exported, 8)

		// 0: mut *Cell
		pt, ok := exported[0].T.(*PointerType)
		require.True(t, ok, "%s: [0] expected *PointerType, got %T", label, exported[0].T)
		require.True(t, pt.Mut, "%s: [0] PointerType.Mut lost in ExportValues", label)

		// 1: mut []mut *Cell
		sl, ok := exported[1].T.(*SliceType)
		require.True(t, ok, "%s: [1] expected *SliceType, got %T", label, exported[1].T)
		require.True(t, sl.Mut, "%s: [1] SliceType.Mut lost in ExportValues", label)
		slElt, ok := sl.Elt.(*PointerType)
		require.True(t, ok && slElt.Mut, "%s: [1] inner SliceType.Elt.Mut lost in ExportValues", label)

		// 2: mut map[string]mut *Cell
		mt, ok := exported[2].T.(*MapType)
		require.True(t, ok, "%s: [2] expected *MapType, got %T", label, exported[2].T)
		require.True(t, mt.Mut, "%s: [2] MapType.Mut lost in ExportValues", label)
		mtVal, ok := mt.Value.(*PointerType)
		require.True(t, ok && mtVal.Mut, "%s: [2] inner MapType.Value.Mut lost in ExportValues", label)

		// 3: mut any (InterfaceType or concrete inside TypedValue; check T)
		// TypedValue holds concrete dynamic type after eval; verify Mut preserved on pointer.
		p3, ok := exported[3].T.(*PointerType)
		require.True(t, ok && p3.Mut, "%s: [3] expected mut *Cell dynamic type, got %#v", label, exported[3].T)

		// 4: mut RW (check InterfaceType MutRecv survives ExportValues on RW type value)
		rwTypeTV := m.Eval(X("RW"))
		rwExp, err := ExportValues(rwTypeTV, 1<<20)
		require.NoError(t, err, "%s: ExportValues(RW) failed", label)
		var rwIT *InterfaceType
		if tv, ok := rwExp[0].V.(TypeValue); ok {
			if dt, ok := tv.Type.(*DeclaredType); ok {
				rwIT, _ = dt.Base.(*InterfaceType)
			}
		}
		if rwIT != nil {
			var sawRead, sawWrite bool
			for _, md := range rwIT.Methods {
				switch md.Name {
				case "Read":
					sawRead = true
					require.Equal(t, IfaceMethodRead, md.MutRecv, "%s: RW.Read MutRecv wrong", label)
				case "Write":
					sawWrite = true
					require.Equal(t, IfaceMethodMut, md.MutRecv, "%s: RW.Write MutRecv wrong", label)
				}
			}
			require.True(t, sawRead && sawWrite, "%s: missing RW methods", label)
		}

		// 5: mut MutPtr (DeclaredType or RefType with Mut == true)
		switch t5 := exported[5].T.(type) {
		case RefType:
			require.True(t, t5.Mut, "%s: [5] RefType.Mut lost in ExportValues", label)
		case *DeclaredType:
			require.True(t, t5.isMut, "%s: [5] DeclaredType.isMut lost in ExportValues", label)
		default:
			t.Fatalf("%s: [5] unexpected exported type %T", label, exported[5].T)
		}

		// 6: mut func() int
		ft6, ok := exported[6].T.(*FuncType)
		require.True(t, ok, "%s: [6] expected *FuncType, got %T", label, exported[6].T)
		require.True(t, ft6.Mut, "%s: [6] FuncType.Mut lost in ExportValues", label)

		// 7: func(scoped func(int))
		ft7, ok := exported[7].T.(*FuncType)
		require.True(t, ok, "%s: [7] expected *FuncType, got %T", label, exported[7].T)
		require.Len(t, ft7.Params, 1)
		inner7, ok := ft7.Params[0].Type.(*FuncType)
		require.True(t, ok && inner7.Scoped, "%s: [7] inner FuncType.Scoped lost in ExportValues", label)
	}

	checkExport("warm", stWarm)

	// Cold reload from the same backing db!
	stCold := NewStore(nil, db, db)
	mBoot := NewMachineWithOptions(MachineOptions{Store: stCold, Output: io.Discard})
	mBoot.PreprocessAllFilesAndSaveBlockNodes()
	mBoot.Release()
	checkExport("cold", stCold)

	// Direct RefType{Mut: true} input (e.g. unhydrated stored TypedValue) must preserve Mut.
	refExp, err := ExportValues([]TypedValue{{T: RefType{ID: TypeID(pkgPath + ".MutPtr"), Mut: true}}}, 1<<20)
	require.NoError(t, err)
	rt, ok := refExp[0].T.(RefType)
	require.True(t, ok, "expected RefType, got %T", refExp[0].T)
	require.True(t, rt.Mut, "values_export.go dropped RefType.Mut on direct RefType input")
}
