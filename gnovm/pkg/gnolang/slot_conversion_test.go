package gnolang

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConvertForSlotRefusesZeroPkgIDOwner(t *testing.T) {
	t.Parallel()

	victim := NewRealm("gno.land/r/test/victim")
	m := &Machine{
		Realm: victim,
		Alloc: NewAllocator(0),
	}

	sliceT := &SliceType{Elt: IntType}
	evilT := &DeclaredType{PkgPath: "gno.land/p/test/evil", Name: "Ints", Base: sliceT}

	// A realm-owned mutable value written through a converted pointer whose
	// target variable has a zero (unstamped) owner must be refused.
	victimArr := &ArrayValue{List: []TypedValue{{T: IntType}}}
	victimArr.SetPkgID(victim.ID)
	tv := TypedValue{T: sliceT, V: &SliceValue{Base: victimArr, Length: 1, Maxcap: 1}}

	sc := slotConversion{slotType: evilT, owner: PkgID{}}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		m.convertForSlot(&tv, sc)
	}()
	ex, ok := recovered.(*Exception)
	require.True(t, ok, "expected *Exception panic, got %T: %v", recovered, recovered)
	require.Equal(t, "illegal conversion of readonly or externally stored value", ex.Value.GetString())

	// An unstamped value written into a zero-owner variable is still allowed.
	unstampedArr := &ArrayValue{List: []TypedValue{{T: IntType}}}
	unstampedTV := TypedValue{T: sliceT, V: &SliceValue{Base: unstampedArr, Length: 1, Maxcap: 1}}
	require.NotPanics(t, func() {
		m.convertForSlot(&unstampedTV, sc)
	})
	require.Equal(t, evilT, unstampedTV.T)
}

// Another realm's slice, in the two cases where the owner check must not add to
// what T(x) refuses.
func TestConvertForSlotAllowsWhatAConversionAllows(t *testing.T) {
	mine := NewRealm("gno.land/r/test/mine")
	ints := &SliceType{Elt: IntType}
	from := &DeclaredType{PkgPath: mine.Path, Name: "From", Base: ints}
	to := &DeclaredType{PkgPath: mine.Path, Name: "To", Base: ints}

	for _, tc := range []struct {
		name  string
		realm *Realm
		owner PkgID
	}{
		{"a realm converts its own type into its own variable", mine, mine.ID},
		{"an external _test package runs in no realm", nil, PkgID{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &Machine{
				Realm:   tc.realm,
				Alloc:   NewAllocator(0),
				Package: &PackageValue{PkgPath: mine.Path, PkgID: mine.ID},
			}
			arr := &ArrayValue{List: []TypedValue{{T: IntType}}}
			arr.SetPkgID(PkgIDFromPkgPath("gno.land/r/test/other"))
			tv := TypedValue{T: from, V: &SliceValue{Base: arr, Length: 1, Maxcap: 1}}
			require.NotPanics(t, func() {
				m.convertForSlot(&tv, slotConversion{slotType: to, owner: tc.owner})
			})
			require.Equal(t, Type(to), tv.T)
		})
	}
}

// A write that needs no conversion must not take one, which would cost more gas.
// A type loaded from the store is another object than the one in memory, so two
// objects can be one type.
func TestSlotConversionFor_NotNeeded(t *testing.T) {
	const pkg = "gno.land/r/test/mine"
	ints := func() Type { return &SliceType{Elt: IntType} }
	flag := func() Type { return &DeclaredType{PkgPath: pkg, Name: "Flag", Base: BoolType, sealed: true} }
	myByte := &DeclaredType{PkgPath: pkg, Name: "Byte", Base: Uint8Type, sealed: true}
	for _, tc := range []struct {
		name      string
		elt, slot Type
	}{
		{"one undeclared type, two objects", ints(), ints()},
		{"one declared type, two objects", flag(), flag()},
		{"a byte of a byte-backed array", myByte, DataByteType},
		{"an interface variable", &InterfaceType{}, flag()},
		{"a nil interface variable", &InterfaceType{}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := &HeapItemValue{Value: TypedValue{T: tc.slot}}
			ptr := TypedValue{T: &PointerType{Elt: tc.elt}, V: PointerValue{TV: &target.Value, Base: target}}
			if sc := slotConversionFor(&ptr); sc.needed() {
				t.Errorf("the write converts its value to %v, want no conversion", sc.slotType)
			}
		})
	}
}

// A variable whose type was not loaded must stop the write. It would otherwise
// pass for a variable of an undeclared type, which needs no conversion.
func TestSlotConversionFor_UnloadedType(t *testing.T) {
	strs := &SliceType{Elt: StringType}
	target := &HeapItemValue{Value: TypedValue{T: RefType{ID: "gno.land/p/test/mut.Strings"}}}
	ptr := TypedValue{T: &PointerType{Elt: strs}, V: PointerValue{TV: &target.Value, Base: target}}
	defer func() {
		if r, _ := recover().(string); !strings.Contains(r, "unloaded type") {
			t.Errorf("panic %q, want one about an unloaded type", r)
		}
	}()
	slotConversionFor(&ptr)
}
