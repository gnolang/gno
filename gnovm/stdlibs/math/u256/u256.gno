// Package u256 runs 256-bit unsigned multiplication and division natively.
// A value is four uint64 limbs, least significant first, as in
// gno.land/p/gnoswap/uint256. No function panics: callers check divisors.
package u256

// Mul returns the low 256 bits of x*y, and whether the product needs more.
func Mul(x, y [4]uint64) (z [4]uint64, overflow bool) // injected

// DivMod returns x/y and x%y. Both are zero when y is zero.
func DivMod(x, y [4]uint64) (q, r [4]uint64) // injected

// MulMod returns x*y mod m over the full 512-bit product; zero when m is zero.
func MulMod(x, y, m [4]uint64) [4]uint64 // injected

// MulDiv returns floor(x*y/d) over the full 512-bit product, whether the
// division left a remainder, and whether the quotient exceeds 256 bits.
// The quotient is zero when overflow is set. A zero d sets overflow only.
func MulDiv(x, y, d [4]uint64) (q [4]uint64, inexact, overflow bool) // injected
