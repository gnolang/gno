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
	// floor(23*b/3) == MAX_UINT256 with a remainder, so rounding up overflows.
	b := MustFromDecimal("15103315987476025490030998044611466241730867565083551831233597914075625605209")
	wantPanic(t, "overflow: result("+maxStr+") + 1 would exceed MAX_UINT256", func() {
		MulDivRoundingUp(NewUint(23), b, NewUint(3))
	})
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
