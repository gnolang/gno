package u256

import "testing"

const max = ^uint64(0)

func TestKnownAnswers(t *testing.T) {
	all := [4]uint64{max, max, max, max}
	one := [4]uint64{1, 0, 0, 0}
	two := [4]uint64{2, 0, 0, 0}

	if z, of := Mul(all, two); z != [4]uint64{max - 1, max, max, max} || !of {
		t.Errorf("Mul(max, 2) = %v, %v", z, of)
	}
	if q, r := DivMod(all, two); q != [4]uint64{max, max, max, max >> 1} || r != one {
		t.Errorf("DivMod(max, 2) = %v, %v", q, r)
	}
	if q, r := DivMod(one, [4]uint64{}); q != ([4]uint64{}) || r != ([4]uint64{}) {
		t.Errorf("DivMod by zero = %v, %v", q, r)
	}
	// (2^256-1)^2 mod (2^256-2) == 1
	if m := MulMod(all, all, [4]uint64{max - 1, max, max, max}); m != one {
		t.Errorf("MulMod = %v", m)
	}
	// max*max/max == max exactly; max*max/1 overflows.
	if q, inexact, of := MulDiv(all, all, all); q != all || inexact || of {
		t.Errorf("MulDiv(max, max, max) = %v, %v, %v", q, inexact, of)
	}
	if _, _, of := MulDiv(all, all, one); !of {
		t.Error("MulDiv(max, max, 1) should overflow")
	}
	if q, inexact, of := MulDiv(two, [4]uint64{3, 0, 0, 0}, [4]uint64{4, 0, 0, 0}); q != one || !inexact || of {
		t.Errorf("MulDiv(2, 3, 4) = %v, %v, %v", q, inexact, of)
	}
	// Only the top product limb is set: 2^255 * 2^193 = 2^448.
	if z, of := Mul([4]uint64{0, 0, 0, 1 << 63}, [4]uint64{0, 0, 0, 2}); z != ([4]uint64{}) || !of {
		t.Errorf("Mul(2^255, 2^193) = %v, %v", z, of)
	}
	// Only product limb 5, then only limb 6: 2^192 * 2^128 and 2^192 * 2^192.
	for _, y := range [][4]uint64{{0, 0, 1, 0}, {0, 0, 0, 1}} {
		if z, of := Mul([4]uint64{0, 0, 0, 1}, y); z != ([4]uint64{}) || !of {
			t.Errorf("Mul(2^192, %v) = %v, %v", y, z, of)
		}
	}
	if m := MulMod(all, all, [4]uint64{}); m != ([4]uint64{}) {
		t.Errorf("MulMod by zero = %v", m)
	}
}
