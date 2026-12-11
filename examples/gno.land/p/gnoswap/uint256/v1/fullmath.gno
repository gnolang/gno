// REF: https://github.com/Uniswap/v3-core/blob/main/contracts/libraries/FullMath.sol

// fullmath implements Uniswap V3's FullMath library.
//
// This library provides advanced fixed-point math operations that are essential
// for Uniswap V3's tick math and liquidity calculations. It enables precise
// calculations of (a * b / denominator) with full 512-bit intermediate precision.
//
// NOTE: Unlike the base arithmetic methods in the uint256 package, which return
// low-256-bit values (or values plus overflow flags in their `*Overflow`
// variants), functions in this file panic on invalid inputs to maintain
// behavioral compatibility with the original Solidity implementation.
//
// This design choice is intentional because:
// 1. These functions are typically used in hot paths where error handling would add overhead
// 2. Invalid inputs (like zero denominator) represent programming errors, not runtime conditions
// 3. Staying close to the Solidity implementation makes protocol porting more reliable
//
// If you need error-returning versions, wrap these functions with appropriate error handling.
package uint256

import "math/u256"

// MulDiv computes floor((a * b) / denominator) with a full 512-bit intermediate product.
//
// Parameters:
//   - a: First non-negative 256-bit multiplicand.
//   - b: Second non-negative 256-bit multiplicand.
//   - denominator: Non-zero 256-bit divisor.
//
// Returns:
//   - quotient: The exact floor quotient when it fits in 256 bits.
//
// Panics if denominator is zero or the quotient is at least 2^256.
func MulDiv(a, b, denominator *Uint) *Uint {
	q, _ := mulDiv(a, b, denominator)
	return q
}

// MulDivRoundingUp computes ceil((a * b) / denominator) with a full 512-bit intermediate product.
//
// Parameters:
//   - a: First non-negative 256-bit multiplicand.
//   - b: Second non-negative 256-bit multiplicand.
//   - denominator: Non-zero 256-bit divisor.
//
// Returns:
//   - quotient: The ceiling quotient; it is one greater than the floor quotient
//     exactly when the product has a non-zero remainder.
//
// Panics if denominator is zero or rounding the result exceeds 256 bits.
func MulDivRoundingUp(a, b, denominator *Uint) *Uint {
	q, inexact := mulDiv(a, b, denominator)
	if !inexact {
		return q
	}
	for i := range q {
		if q[i]++; q[i] != 0 {
			return q
		}
	}
	panic("overflow: result(" + MaxUint256().ToString() + ") + 1 would exceed MAX_UINT256")
}

// mulDiv returns floor(a*b/denominator) and whether a remainder was left.
func mulDiv(a, b, denominator *Uint) (*Uint, bool) {
	q, inexact, overflow := u256.MulDiv([4]uint64(*a), [4]uint64(*b), [4]uint64(*denominator))
	if overflow { // also reported for a zero denominator
		if denominator.IsZero() {
			panic("denominator must be greater than 0")
		}
		// Overflow means hi >= denominator; rebuild hi for the original message.
		p := umul(a, b)
		hi := Uint{p[4], p[5], p[6], p[7]}
		panic("overflow: denominator(" + denominator.ToString() + ") must be greater than hi(" + hi.ToString() + ")")
	}
	z := Uint(q)
	return &z, inexact
}

// DivRoundingUp computes ceil(x / y) for unsigned 256-bit operands.
//
// Parameters:
//   - x: Non-negative 256-bit dividend.
//   - y: Non-zero 256-bit divisor.
//
// Returns:
//   - quotient: The quotient rounded toward positive infinity.
//
// Panics if y is zero.
func DivRoundingUp(x, y *Uint) *Uint {
	div, mod := new(Uint).DivMod(x, y, new(Uint))
	if !mod.IsZero() {
		div.Add(div, &Uint{1, 0, 0, 0})
	}
	return div
}
