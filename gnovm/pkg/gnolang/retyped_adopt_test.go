package gnolang

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAssignNewObjectIDRefusesZeroPkgIDRetyped(t *testing.T) {
	t.Parallel()

	rlm := NewRealm("gno.land/r/test/victim")

	// Zero-PkgID (unstamped) object marked isRetyped must be refused when
	// adopted into a realm.
	unstamped := &HeapItemValue{}
	unstamped.GetObjectInfo().isRetyped = true
	require.True(t, unstamped.GetObjectID().PkgID.IsZero())
	require.PanicsWithValue(t, "cannot store a variable of a run script after converting a pointer to it", func() {
		rlm.assignNewObjectID(nil, unstamped)
	})

	// A realm's own variable (PkgID == rlm.ID) marked isRetyped is NOT changing
	// owners and must still be storable by that realm.
	own := &HeapItemValue{}
	own.SetPkgID(rlm.ID)
	own.GetObjectInfo().isRetyped = true
	require.NotPanics(t, func() {
		oid := rlm.assignNewObjectID(nil, own)
		require.Equal(t, rlm.ID, oid.PkgID)
		require.NotZero(t, oid.NewTime)
	})
}

func TestRetypesForeignVariableAllObjectBases(t *testing.T) {
	t.Parallel()

	victim := NewRealm("gno.land/r/test/victim")
	attacker := NewRealm("gno.land/r/test/attacker")
	m := &Machine{Realm: attacker}

	sliceT := &SliceType{Elt: IntType}
	evilT := &DeclaredType{PkgPath: "gno.land/p/test/evil", Name: "Ints", Base: sliceT}
	fromPtrT := &PointerType{Elt: sliceT}
	toPtrT := &PointerType{Elt: evilT}
	sameElemNamedPtrT := &DeclaredType{PkgPath: "gno.land/r/test/attacker", Name: "MyPtr", Base: fromPtrT}

	// Foreign *StructValue base must be rejected when element type changes.
	sv := &StructValue{Fields: []TypedValue{{T: sliceT}}}
	sv.SetPkgID(victim.ID)
	structPtr := &TypedValue{T: fromPtrT, V: PointerValue{TV: &sv.Fields[0], Base: sv, Index: 0}}
	require.True(t, m.retypesForeignVariable(structPtr, toPtrT))
	require.False(t, m.retypesForeignVariable(structPtr, sameElemNamedPtrT))

	// Foreign *ArrayValue base must also be rejected when element type changes.
	av := &ArrayValue{List: []TypedValue{{T: sliceT}}}
	av.SetPkgID(victim.ID)
	arrPtr := &TypedValue{T: fromPtrT, V: PointerValue{TV: &av.List[0], Base: av, Index: 0}}
	require.True(t, m.retypesForeignVariable(arrPtr, toPtrT))
	require.False(t, m.retypesForeignVariable(arrPtr, sameElemNamedPtrT))

	// Own-realm *StructValue base is allowed.
	ownSV := &StructValue{Fields: []TypedValue{{T: sliceT}}}
	ownSV.SetPkgID(attacker.ID)
	ownPtr := &TypedValue{T: fromPtrT, V: PointerValue{TV: &ownSV.Fields[0], Base: ownSV, Index: 0}}
	require.False(t, m.retypesForeignVariable(ownPtr, toPtrT))
}

func TestCheckDerefRelabelRefusesZeroPkgIDBase(t *testing.T) {
	t.Parallel()

	victim := NewRealm("gno.land/r/test/victim")
	// Even when m.Realm IS the value's owner, a zero-PkgID base must not be
	// treated as belonging to m.Realm.
	m := &Machine{Realm: victim}

	sliceT := &SliceType{Elt: IntType}
	evilT := &DeclaredType{PkgPath: "gno.land/p/test/evil", Name: "Ints", Base: sliceT}
	evilPtrT := &PointerType{Elt: evilT}

	victimArr := &ArrayValue{List: []TypedValue{{T: IntType}}}
	victimArr.SetPkgID(victim.ID)
	victimSlice := TypedValue{T: sliceT, V: &SliceValue{Base: victimArr, Length: 1, Maxcap: 1}}

	unstampedBase := &HeapItemValue{Value: victimSlice}
	require.True(t, unstampedBase.GetObjectID().PkgID.IsZero())
	ptr := &TypedValue{T: evilPtrT, V: PointerValue{TV: &unstampedBase.Value, Base: unstampedBase}}

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		m.checkDerefRelabel(ptr)
	}()
	ex, ok := recovered.(*Exception)
	require.True(t, ok, "expected *Exception panic, got %T: %v", recovered, recovered)
	require.Equal(t, "illegal conversion of readonly or externally stored value", ex.Value.GetString())

	// An unstamped value in an unstamped base is still allowed.
	unstampedArr := &ArrayValue{List: []TypedValue{{T: IntType}}}
	unstampedSlice := TypedValue{T: sliceT, V: &SliceValue{Base: unstampedArr, Length: 1, Maxcap: 1}}
	unstampedBase.Value = unstampedSlice
	require.NotPanics(t, func() {
		m.checkDerefRelabel(ptr)
	})
}
