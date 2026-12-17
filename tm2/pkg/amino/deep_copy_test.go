package amino_test

import (
	"errors"
	"math/big"
	"testing"

	amino "github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type DCFoo1 struct{ a string }

func newDCFoo1(a string) *DCFoo1                  { return &DCFoo1{a: a} }
func (dcf *DCFoo1) MarshalAmino() (string, error) { return dcf.a, nil }
func (dcf *DCFoo1) UnmarshalAmino(s string) error { dcf.a = s; return nil }

func TestDeepCopyFoo1(t *testing.T) {
	t.Parallel()

	dcf1 := newDCFoo1("foobar")
	dcf2 := amino.DeepCopy(dcf1).(*DCFoo1)
	assert.Equal(t, "foobar", dcf2.a)
}

type DCFoo2 struct{ a string }

func newDCFoo2(a string) *DCFoo2                  { return &DCFoo2{a: a} }
func (dcf DCFoo2) MarshalAmino() (string, error)  { return dcf.a, nil } // non-pointer receiver
func (dcf *DCFoo2) UnmarshalAmino(s string) error { dcf.a = s; return nil }

func TestDeepCopyFoo2(t *testing.T) {
	t.Parallel()

	dcf1 := newDCFoo2("foobar")
	dcf2 := amino.DeepCopy(dcf1).(*DCFoo2)
	assert.Equal(t, "foobar", dcf2.a)
}

type DCFoo3 struct{ a string }

func newDCFoo3(a string) *DCFoo3                  { return &DCFoo3{a: a} }
func (dcf DCFoo3) MarshalAmino() (string, error)  { return dcf.a, nil }
func (dcf *DCFoo3) UnmarshalAmino(s []byte) error { dcf.a = string(s); return nil } // mismatch type

func TestDeepCopyFoo3(t *testing.T) {
	t.Parallel()

	dcf1 := newDCFoo3("foobar")
	dcf2 := amino.DeepCopy(dcf1).(*DCFoo3)
	assert.Equal(t, "", dcf2.a)
}

type DCFoo4 struct{ a string }

func newDCFoo4(a string) *DCFoo4                  { return &DCFoo4{a: a} }
func (dcf *DCFoo4) DeepCopy() *DCFoo4             { return &DCFoo4{"good"} }
func (dcf DCFoo4) MarshalAmino() (string, error)  { return dcf.a, nil }
func (dcf *DCFoo4) UnmarshalAmino(s string) error { dcf.a = s; return nil } // mismatch type

func TestDeepCopyFoo4(t *testing.T) {
	t.Parallel()

	dcf1 := newDCFoo4("foobar")
	dcf2 := amino.DeepCopy(dcf1).(*DCFoo4)
	assert.Equal(t, "good", dcf2.a)
}

type DCFoo5 struct{ a string }

func newDCFoo5(a string) *DCFoo5                  { return &DCFoo5{a: a} }
func (dcf DCFoo5) DeepCopy() DCFoo5               { return DCFoo5{"good"} }
func (dcf DCFoo5) MarshalAmino() (string, error)  { return dcf.a, nil }
func (dcf *DCFoo5) UnmarshalAmino(s string) error { dcf.a = s; return nil } // mismatch type

func TestDeepCopyFoo5(t *testing.T) {
	t.Parallel()

	dcf1 := newDCFoo5("foobar")
	dcf2 := amino.DeepCopy(dcf1).(*DCFoo5)
	assert.Equal(t, "good", dcf2.a)
}

type DCFoo6 struct{ a string }

func newDCFoo6(a string) *DCFoo6     { return &DCFoo6{a: a} }
func (dcf *DCFoo6) DeepCopy() DCFoo6 { return DCFoo6{"good"} }

func TestDeepCopyFoo6(t *testing.T) {
	t.Parallel()

	dcf1 := newDCFoo6("foobar")
	dcf2 := amino.DeepCopy(dcf1).(*DCFoo6)
	assert.Equal(t, "good", dcf2.a)
}

type DCFoo7 struct{ a string }

func newDCFoo7(a string) *DCFoo7     { return &DCFoo7{a: a} }
func (dcf DCFoo7) DeepCopy() *DCFoo7 { return &DCFoo7{"good"} }

func TestDeepCopyFoo7(t *testing.T) {
	t.Parallel()

	dcf1 := newDCFoo7("foobar")
	dcf2 := amino.DeepCopy(dcf1).(*DCFoo7)
	assert.Equal(t, "good", dcf2.a)
}

type DCFoo8 struct{ a string }

func newDCFoo8(a string) *DCFoo8                  { return &DCFoo8{a: a} }
func (dcf DCFoo8) MarshalAmino() (string, error)  { return "", errors.New("uh oh") } // error
func (dcf *DCFoo8) UnmarshalAmino(s string) error { dcf.a = s; return nil }

func TestDeepCopyFoo8(t *testing.T) {
	t.Parallel()

	dcf1 := newDCFoo8("foobar")
	assert.Panics(t, func() { amino.DeepCopy(dcf1) })
}

type DCFoo9 struct{ a string }

func newDCFoo9(a string) *DCFoo9                  { return &DCFoo9{a: a} }
func (dcf DCFoo9) MarshalAmino() (string, error)  { return dcf.a, nil }
func (dcf *DCFoo9) UnmarshalAmino(s string) error { return errors.New("uh oh") } // error

func TestDeepCopyFoo9(t *testing.T) {
	t.Parallel()

	dcf1 := newDCFoo9("foobar")
	assert.Panics(t, func() { amino.DeepCopy(dcf1) })
}

type DCInterface1 struct {
	Foo any
}

func TestDeepCopyInterface1(t *testing.T) {
	t.Parallel()

	dci1 := DCInterface1{Foo: nil}
	dci2 := amino.DeepCopy(dci1).(DCInterface1)
	assert.Nil(t, dci2.Foo)
}

func TestDeepCopyInterface2(t *testing.T) {
	t.Parallel()

	dci1 := DCInterface1{Foo: "foo"}
	dci2 := amino.DeepCopy(dci1).(DCInterface1)
	assert.Equal(t, "foo", dci2.Foo)
}

func TestDeepCopySlice(t *testing.T) {
	t.Parallel()

	src := []int{1, 2, 3}
	cpy := amino.DeepCopy(src).([]int)
	src[0] = 999
	assert.Equal(t, 1, cpy[0])

	type dcItem struct {
		N int
	}
	srcStruct := []dcItem{{N: 1}, {N: 2}}
	cpyStruct := amino.DeepCopy(srcStruct).([]dcItem)
	srcStruct[0].N = 999
	assert.Equal(t, 1, cpyStruct[0].N)

	var nilInts []int
	assert.Nil(t, amino.DeepCopy(nilInts))

	nilBz := []byte(nil)
	ptr := &nilBz
	cpyPtr := amino.DeepCopy(ptr).(*[]byte)
	assert.Nil(t, *cpyPtr)
}

// TestDeepCopyPointerToStruct covers the pointer -> struct -> slice path.
func TestDeepCopyPointerToStruct(t *testing.T) {
	t.Parallel()

	type dcInner struct {
		Ints []int
		Bz   *[]byte
	}
	type dcOuter struct {
		Inner *dcInner
	}

	nilBz := []byte(nil)
	src := &dcOuter{Inner: &dcInner{Ints: []int{1, 2, 3}, Bz: &nilBz}}
	cpy := amino.DeepCopy(src).(*dcOuter)

	src.Inner.Ints[0] = 999
	assert.Equal(t, 1, cpy.Inner.Ints[0])
	assert.Nil(t, *cpy.Inner.Bz)
}

// TestDeepCopyNilBehindPointer covers nil slice, map, pointer and interface
// values reached through a pointer, which must be copied as nil rather than
// panic or turn into an empty value.
func TestDeepCopyNilBehindPointer(t *testing.T) {
	t.Parallel()

	var nilSlice []int
	assert.Nil(t, *amino.DeepCopy(&nilSlice).(*[]int))

	var nilMap map[string]int
	assert.Nil(t, *amino.DeepCopy(&nilMap).(*map[string]int))

	var nilPtr *int
	assert.Nil(t, *amino.DeepCopy(&nilPtr).(**int))

	var nilIface any
	assert.Nil(t, *amino.DeepCopy(&nilIface).(*any))
}

// TestDeepCopyMap covers the map branch, asserting that map values are
// deep-copied rather than shared with the source.
func TestDeepCopyMap(t *testing.T) {
	t.Parallel()

	src := map[string][]int{"a": {1, 2, 3}}
	cpy := amino.DeepCopy(src).(map[string][]int)

	src["a"][0] = 999
	assert.Equal(t, 1, cpy["a"][0])
}

// Exercise each value both directly and behind an interface. Replacing the
// source entry must leave the copied container intact, even for shared values.
func testDeepCopyElements[T any](t *testing.T, name string, value T, check func(*testing.T, T)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		testDeepCopyContainers(t, value, check)
		t.Run("interface", func(t *testing.T) {
			testDeepCopyContainers(t, any(value), func(t *testing.T, got any) {
				t.Helper()
				check(t, got.(T))
			})
		})
	})
}

func testDeepCopyContainers[T any](t *testing.T, value T, check func(*testing.T, T)) {
	t.Helper()
	t.Run("map", func(t *testing.T) {
		src := map[string]T{"a": value}
		var cpy map[string]T
		require.NotPanics(t, func() { cpy = amino.DeepCopy(src).(map[string]T) })
		delete(src, "a")
		require.Contains(t, cpy, "a")
		check(t, cpy["a"])
	})
	t.Run("slice", func(t *testing.T) {
		src := []T{value}
		var cpy []T
		require.NotPanics(t, func() { cpy = amino.DeepCopy(src).([]T) })
		clear(src)
		require.Len(t, cpy, 1)
		check(t, cpy[0])
	})
}

func TestDeepCopyElements(t *testing.T) {
	t.Parallel()

	n := big.NewInt(42)
	testDeepCopyElements(t, "big.Int", n, func(t *testing.T, got *big.Int) {
		t.Helper()
		assert.Equal(t, big.NewInt(42), got)
		n.SetInt64(43)
		defer n.SetInt64(42)
		assert.Equal(t, big.NewInt(42), got)
	})
	testDeepCopyElements(t, "amino", DCFoo2{"kept"}, func(t *testing.T, got DCFoo2) {
		t.Helper()
		assert.Equal(t, "kept", got.a)
	})
	testDeepCopyElements(t, "complex64", 1+2i, func(t *testing.T, got complex64) {
		t.Helper()
		assert.Equal(t, complex64(1+2i), got)
	})
	testDeepCopyElements(t, "complex128", 3+4i, func(t *testing.T, got complex128) {
		t.Helper()
		assert.Equal(t, 3+4i, got)
	})
	testDeepCopyElements(t, "uintptr", 42, func(t *testing.T, got uintptr) {
		t.Helper()
		assert.Equal(t, uintptr(42), got)
	})

	ch := make(chan int, 1)
	testDeepCopyElements(t, "chan", ch, func(t *testing.T, got chan int) {
		t.Helper()
		require.Equal(t, ch, got)
		ch <- 42
		assert.Equal(t, 42, <-got)
	})
	calls := 0
	testDeepCopyElements(t, "func", func() { calls++ }, func(t *testing.T, got func()) {
		t.Helper()
		before := calls
		require.NotNil(t, got)
		got()
		assert.Equal(t, before+1, calls)
	})
}

func TestDeepCopyNilElements(t *testing.T) {
	t.Parallel()

	values := []any{nil, (*big.Int)(nil), (chan int)(nil), (func())(nil)}
	assert.Equal(t, values, amino.DeepCopy(values))
	src := map[string]any{"nil": nil, "typed": (*big.Int)(nil)}
	assert.Equal(t, src, amino.DeepCopy(src))
}

func TestDeepCopyBigIntFields(t *testing.T) {
	t.Parallel()

	type amount struct {
		Value big.Int
		Ptr   *big.Int
	}
	src := amount{Ptr: big.NewInt(42)}
	src.Value.SetInt64(-42)
	cpy := amino.DeepCopy(src).(amount)
	src.Value.SetInt64(1)
	src.Ptr.SetInt64(2)
	assert.Equal(t, big.NewInt(-42), &cpy.Value)
	assert.Equal(t, big.NewInt(42), cpy.Ptr)
}

func TestDeepCopyMapHooks(t *testing.T) {
	t.Parallel()

	// DeepCopy takes precedence over the Amino pair.
	src := map[string]DCFoo5{"a": {"original"}}
	assert.Equal(t, "good", amino.DeepCopy(src).(map[string]DCFoo5)["a"].a)
	assert.PanicsWithError(t, "uh oh", func() {
		amino.DeepCopy(map[string]DCFoo8{"a": {}})
	})
}
