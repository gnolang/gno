package gnolang

import (
	"strings"
	"testing"
)

// TestDoOpAssign_DuplicateNameLHS_LeftToRight: `a, a, …, a = 1, 2, …, n` —
// NameExpr LHS all aliasing the same block slot. Covers the forward-Assign2
// half of the fix: the rightmost RHS (rvs[n-1] == n) wins.
// (NameExpr's PopAsPointer consumes no value-stack sub-evals, so this case
// does not exercise per-LHS operand-frame addressing — that's what
// TestDoOpAssign_DistinctIndexLHS_InPlaceFrames covers.)
func TestDoOpAssign_DuplicateNameLHS_LeftToRight(t *testing.T) {
	for _, n := range []int{2, 3, 5, 17} {
		m := benchMachine()
		blk, nxs := benchBlockVars(m, 1)
		lhs := make([]Expr, n)
		for i := range n {
			lhs[i] = nxs[0] // every LHS points to the SAME slot
		}
		stmt := &AssignStmt{Lhs: lhs, Op: ASSIGN}

		blk.Values[0] = TypedValue{T: IntType, N: i2n(0)}
		for i := range n {
			m.PushValue(TypedValue{T: IntType, N: i2n(int64(i + 1))}) // rvs = 1,2,...,n
		}
		m.PushStmt(stmt)
		m.doOpAssign()

		if got, want := blk.Values[0].GetInt(), int64(n); got != want {
			t.Errorf("n=%d: got %d, want %d (rightmost RHS should win)", n, got, want)
		}
		if got := len(m.Values); got != 0 {
			t.Errorf("n=%d: value stack: got %d values left, want 0", n, got)
		}
		m.Release()
	}
}

// TestDoOpAssign_DistinctIndexLHS_InPlaceFrames: `s[0], s[1] = 10, 20` —
// IndexExpr LHS with distinct indices on the same slice. doOpAssign resolves
// each LHS forward (left to right) from its own operand frame, read in place
// from the value-stack window. If the per-LHS offset arithmetic were wrong
// (e.g. frames addressed in the wrong order), lvs[0] would resolve to slice[1]
// and vice versa, swapping the final element values.
func TestDoOpAssign_DistinctIndexLHS_InPlaceFrames(t *testing.T) {
	m := benchMachine()
	defer m.Release()

	st := m.Alloc.NewType(&SliceType{Elt: IntType})
	baseArray := m.Alloc.NewListArray(nil, 2)
	baseArray.List[0] = TypedValue{T: IntType, N: i2n(0)}
	baseArray.List[1] = TypedValue{T: IntType, N: i2n(0)}
	sv := m.Alloc.NewSlice(baseArray, 0, 2, 2)

	ix := &IndexExpr{} // shape-only placeholder; PopAsPointer reads from the stack, not the AST
	stmt := &AssignStmt{Lhs: []Expr{ix, ix}, Op: ASSIGN}

	// Production push order (per op_exec.go AssignStmt case + PushForPointer):
	// Lhs[0].X, Lhs[0].Index, Lhs[1].X, Lhs[1].Index, Rhs[0], Rhs[1].
	m.PushValue(TypedValue{T: st, V: sv})           // Lhs[0].X
	m.PushValue(TypedValue{T: IntType, N: i2n(0)})  // Lhs[0].Index
	m.PushValue(TypedValue{T: st, V: sv})           // Lhs[1].X
	m.PushValue(TypedValue{T: IntType, N: i2n(1)})  // Lhs[1].Index
	m.PushValue(TypedValue{T: IntType, N: i2n(10)}) // Rhs[0]
	m.PushValue(TypedValue{T: IntType, N: i2n(20)}) // Rhs[1]
	m.PushStmt(stmt)
	m.doOpAssign()

	if got := baseArray.List[0].GetInt(); got != 10 {
		t.Errorf("slice[0]: got %d, want 10 (lvs[0] should resolve to index 0)", got)
	}
	if got := baseArray.List[1].GetInt(); got != 20 {
		t.Errorf("slice[1]: got %d, want 20 (lvs[1] should resolve to index 1)", got)
	}
	if got := len(m.Values); got != 0 {
		t.Errorf("value stack: got %d values left, want 0", got)
	}
}

// TestDoOpAssign_PanicPopsFrames: `s[0], *p = 10, 20` with a nil p panics on
// the second Lhs. The operand frames must leave m.Values whether the op
// returns or panics.
func TestDoOpAssign_PanicPopsFrames(t *testing.T) {
	m := benchMachine()
	defer m.Release()

	st := m.Alloc.NewType(&SliceType{Elt: IntType})
	baseArray := m.Alloc.NewListArray(nil, 1)
	baseArray.List[0] = TypedValue{T: IntType, N: i2n(0)}
	sv := m.Alloc.NewSlice(baseArray, 0, 1, 1)
	pt := m.Alloc.NewType(&PointerType{Elt: IntType})

	stmt := &AssignStmt{Lhs: []Expr{&IndexExpr{}, &StarExpr{}}, Op: ASSIGN}
	m.PushValue(TypedValue{T: st, V: sv})           // Lhs[0].X
	m.PushValue(TypedValue{T: IntType, N: i2n(0)})  // Lhs[0].Index
	m.PushValue(TypedValue{T: pt})                  // Lhs[1].X, a nil pointer
	m.PushValue(TypedValue{T: IntType, N: i2n(10)}) // Rhs[0]
	m.PushValue(TypedValue{T: IntType, N: i2n(20)}) // Rhs[1]
	m.PushStmt(stmt)

	func() {
		defer func() {
			ex, ok := recover().(*Exception)
			if !ok || !strings.Contains(ex.Sprint(m), "nil pointer dereference") {
				t.Fatalf("want a nil dereference Exception, got %v", ex)
			}
		}()
		m.doOpAssign()
	}()

	if got := baseArray.List[0].GetInt(); got != 10 {
		t.Errorf("slice[0]: got %d, want 10 (the write before the panic stays)", got)
	}
	if got := len(m.Values); got != 0 {
		t.Errorf("value stack: got %d values left, want 0", got)
	}
}

// TestDoOpAssign_ConvertedPointerPopsFrames: `*p = v` where p was converted from
// a pointer to a different type. The operands must leave m.Values whether the
// write succeeds, its target is readonly, or the conversion is refused.
func TestDoOpAssign_ConvertedPointerPopsFrames(t *testing.T) {
	const mine = "gno.land/r/test/mine"
	other := ObjectID{PkgID: PkgIDFromPkgPath("gno.land/r/test/other"), NewTime: 1}
	for _, tc := range []struct {
		name            string
		targetID, valID ObjectID
		wantPanic       string
	}{
		{name: "written"},
		{name: "readonly target", targetID: other, wantPanic: "readonly tainted object"},
		{name: "refused conversion", valID: other, wantPanic: "illegal conversion"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := benchMachine()
			defer m.Release()
			m.Realm = NewRealm(mine)
			m.Package = &PackageValue{PkgPath: mine, PkgID: PkgIDFromPkgPath(mine)}

			ints := &SliceType{Elt: IntType}
			named := &DeclaredType{PkgPath: mine, Name: "Ints", Base: ints, sealed: true}
			target := &HeapItemValue{Value: TypedValue{T: named}}
			target.SetObjectID(tc.targetID)
			list := m.Alloc.NewListArray(nil, 1)
			list.SetObjectID(tc.valID)

			m.PushValue(TypedValue{T: &PointerType{Elt: ints}, V: PointerValue{TV: &target.Value, Base: target}})
			m.PushValue(TypedValue{T: ints, V: m.Alloc.NewSlice(list, 0, 1, 1)})
			m.PushStmt(&AssignStmt{Lhs: []Expr{&StarExpr{X: Nx("p")}}, Op: ASSIGN})

			got := ""
			func() {
				defer func() {
					if r := recover(); r != nil {
						got = r.(*Exception).Sprint(m)
					}
				}()
				m.doOpAssign()
			}()

			if tc.wantPanic == "" && got != "" || !strings.Contains(got, tc.wantPanic) {
				t.Fatalf("panic %q, want %q", got, tc.wantPanic)
			}
			if target.Value.T != named {
				t.Errorf("the variable holds a %v, want %v", target.Value.T, named)
			}
			if got := len(m.Values); got != 0 {
				t.Errorf("value stack: got %d values left, want 0", got)
			}
		})
	}
}
