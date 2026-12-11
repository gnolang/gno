package main

import u "gno.land/p/gnoswap/uint256/v1"

func main() {
	a := u.MustFromDecimal("1606938044258990275541962092341162602522202993782792835313721")
	b := u.MustFromDecimal("1267650600228229401496703205383")
	x := u.MustFromDecimal("1329227995784915872903807060280356921")
	y := u.MustFromDecimal("1298074214633706907132624082305031")
	z := u.MustFromDecimal("18446744073709551619")
	c := new(u.Uint)
	var t bool
	for i := 0; i < 200; i++ {
		c = u.MulDivRoundingUp(x, y, z)
	}
	_, _, _, _, _, _, _ = a, b, x, y, z, c, t
}

// Gas:
// 0
