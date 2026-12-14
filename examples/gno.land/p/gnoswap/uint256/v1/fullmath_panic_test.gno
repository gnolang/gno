package uint256

import "testing"

func panicText(f func()) (msg string) {
	defer func() { msg, _ = recover().(string) }()
	f()
	return ""
}

func wantPanic(t *testing.T, want string, f func()) {
	t.Helper()
	if got := panicText(f); got != want {
		t.Errorf("panic = %q, want %q", got, want)
	}
}

// Panic texts predate the math/u256 natives; callers may match on them.
func TestMulDivPanicMessages(t *testing.T) {
	max := MaxUint256()
	maxStr := max.ToString()
	maxMinus1 := new(Uint).Sub(max, NewUint(1)).ToString()

	wantPanic(t, "denominator must be greater than 0", func() {
		MulDiv(NewUint(1), NewUint(1), NewUint(0))
	})
	wantPanic(t, "overflow: denominator(1) must be greater than hi("+maxMinus1+")", func() {
		MulDiv(max, max, NewUint(1))
	})
	// max*y = (y-1)*2^256 + (2^256-y), so hi is y-1: four different limbs.
	y := &Uint{1, 2, 3, 4}
	wantPanic(t, "overflow: denominator(1) must be greater than hi("+new(Uint).Sub(y, NewUint(1)).ToString()+")", func() {
		MulDiv(max, y, NewUint(1))
	})
	wantPanic(t, "division by zero", func() {
		new(Uint).DivMod(NewUint(1), NewUint(0), new(Uint))
	})
	// floor(23*b/3) == MAX_UINT256 with a remainder, so rounding up overflows.
	b := MustFromDecimal("15103315987476025490030998044611466241730867565083551831233597914075625605209")
	wantPanic(t, "overflow: result("+maxStr+") + 1 would exceed MAX_UINT256", func() {
		MulDivRoundingUp(NewUint(23), b, NewUint(3))
	})
}

// A nil operand panics even when another operand is zero: every operand is
// read for the native call. The Gno versions returned early on the zero.
func TestNilOperandPanics(t *testing.T) {
	for name, f := range map[string]func(){
		"MulMod(0, nil, 5)": func() { new(Uint).MulMod(NewUint(0), nil, NewUint(5)) },
		"MulDiv(7, nil, 0)": func() { MulDiv(NewUint(7), nil, NewUint(0)) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s did not panic", name)
				}
			}()
			f()
		}()
	}
}

// With z and m the same pointer, DivMod leaves the remainder there.
func TestDivModSharedResult(t *testing.T) {
	m := new(Uint)
	x := new(Uint).Lsh(NewUint(1), 200)
	m.DivMod(x, NewUint(3), m)
	if got := m.ToString(); got != "1" {
		t.Errorf("m = %s, want 1", got)
	}
}

// With z and x the same pointer and x < y, m gets x before z is cleared.
func TestDivModAliasedDividend(t *testing.T) {
	x, m := NewUint(1), new(Uint)
	x.DivMod(x, NewUint(2), m)
	if x.ToString() != "0" || m.ToString() != "1" {
		t.Errorf("x, m = %s, %s, want 0, 1", x.ToString(), m.ToString())
	}
}

// Rounding up carries out of low limbs that are all ones.
func TestMulDivRoundingUpCarry(t *testing.T) {
	for _, k := range []uint{64, 128, 192} {
		a := new(Uint).Sub(new(Uint).Lsh(NewUint(1), k+1), NewUint(1)) // floor(a/2) = 2^k-1, rem 1
		want := new(Uint).Lsh(NewUint(1), k)
		if got := MulDivRoundingUp(a, NewUint(1), NewUint(2)); !got.Eq(want) {
			t.Errorf("k=%d: got %s, want %s", k, got.ToString(), want.ToString())
		}
	}
}
