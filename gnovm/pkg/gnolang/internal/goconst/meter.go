// Copyright 2026 The Gno Authors. All rights reserved.
// Use of this source code is governed by the Gno LICENSE at the root of
// the repository.

package goconst

import (
	"go/token"
	"math"
	"math/big"
	"math/bits"
)

// A Meter is told each unit of work an operation is about to do, before
// it runs: the representation dispatched on and the size of its
// operands. It knows nothing about gas; the caller prices the work. A
// nil Meter charges nothing.
type Meter interface {
	Charge(w Work)
}

// Work is one operation on one representation.
type Work struct {
	Op    token.Token // the operator, or token.ILLEGAL for a conversion
	Conv  Conv        // the conversion, when Op is token.ILLEGAL
	Rep   Rep         // the representation the operands are matched to
	Bits  int         // the wider operand: bit length (a rational: numerator plus denominator), or bytes of a string; a float + or -: the operands' exponent gap
	Shift uint        // the count of a shift
	Unary bool        // a unary operation (Op is token.SUB, ADD, XOR or NOT)
}

// Rep is the representation an operation dispatches on, in matching
// order: an operation on two representations runs on the greater.
type Rep uint8

const (
	RepNone   Rep = iota
	RepBool       // boolVal
	RepInt64      // int64Val: a machine word
	RepInt        // intVal: *big.Int
	RepRat        // ratVal: *big.Rat, components below 4096 bits
	RepFloat      // floatVal: *big.Float, 512 bits
	RepString     // *stringVal
)

// Conv is a conversion metered on its own.
type Conv uint8

const (
	ConvNone    Conv = iota
	ConvToInt        // ToInt: a Float to an Int
	ConvToFloat      // ToFloat: an Int to a Float
	ConvFloat32      // Float32Val
	ConvFloat64      // Float64Val
	ConvPromote      // Make of a *big.Rat with a component of 4096 bits or more: a 512-bit division
	ConvString       // StringVal: a concatenation flattened
)

func repOf(x Value) (Rep, int) {
	switch x := x.(type) {
	case boolVal:
		return RepBool, 0
	case int64Val:
		return RepInt64, 0
	case intVal:
		return RepInt, x.val.BitLen()
	case ratVal:
		return RepRat, ratBits(x.val)
	case floatVal:
		return RepFloat, 0
	case *stringVal:
		return RepString, len(x.string())
	}
	return RepNone, 0
}

func ratBits(r *big.Rat) int { return r.Num().BitLen() + r.Denom().BitLen() }

// chargeBinary charges m for op on x and y as they will be matched: the
// greater representation, the wider operand.
func chargeBinary(m Meter, op token.Token, x, y Value) {
	if m == nil {
		return
	}
	xr, xb := repOf(x)
	yr, yb := repOf(y)
	r, b := max(xr, yr), max(xb, yb)
	if r == RepFloat && (op == token.ADD || op == token.SUB) {
		// big.Float aligns the mantissas: work and memory grow with the gap.
		b = expGap(x, y)
	}
	m.Charge(Work{Op: op, Rep: r, Bits: b})
}

// expGap is the distance in bits between the binary exponents of two
// non-zero numeric values, 0 when either is zero.
func expGap(x, y Value) int {
	ex, okx := binExp(x)
	ey, oky := binExp(y)
	if !okx || !oky {
		return 0
	}
	if ex < ey {
		ex, ey = ey, ex
	}
	return int(min(ex-ey, int64(math.MaxInt32)))
}

// binExp is the binary exponent of a non-zero numeric value (its bit
// length for an integer), false for zero.
func binExp(x Value) (int64, bool) {
	switch x := x.(type) {
	case int64Val:
		if x == 0 {
			return 0, false
		}
		v := int64(x)
		if v < 0 {
			v = -v // MinInt64 wraps; its length is still 64
		}
		return int64(bits.Len64(uint64(v))), true
	case intVal:
		return int64(x.val.BitLen()), x.val.Sign() != 0
	case ratVal:
		return int64(x.val.Num().BitLen()) - int64(x.val.Denom().BitLen()), x.val.Sign() != 0
	case floatVal:
		return int64(x.val.MantExp(nil)), x.val.Sign() != 0
	}
	return 0, false
}

func chargeUnary(m Meter, op token.Token, x Value) {
	if m == nil {
		return
	}
	r, b := repOf(x)
	m.Charge(Work{Op: op, Rep: r, Bits: b, Unary: true})
}

func chargeConv(m Meter, c Conv, x Value) {
	if m == nil {
		return
	}
	r, b := repOf(x)
	m.Charge(Work{Conv: c, Rep: r, Bits: b})
}
