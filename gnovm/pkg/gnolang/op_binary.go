package gnolang

import (
	"bytes"
	"fmt"
	"math"
	"math/big"

	"github.com/gnolang/gno/gnovm/pkg/gnolang/internal/softfloat"
	"github.com/gnolang/gno/tm2/pkg/overflow"
	"github.com/holiman/uint256"
)

// ----------------------------------------
// Machine ops

func (m *Machine) doOpBinary1() {
	bx := m.PopExpr().(*BinaryExpr)
	switch bx.Op {
	case LAND:
		res := m.PeekValue(1) // re-use
		if res.GetBool() {
			m.PushOp(OpLand)
			// evaluate right
			m.PushExpr(bx.Right)
			m.PushOp(OpEval)
		} else {
			return // done, already false.
		}
	case LOR:
		res := m.PeekValue(1) // re-use
		if res.GetBool() {
			return // done, already true.
		} else {
			m.PushOp(OpLor)
			// evaluate right
			m.PushExpr(bx.Right)
			m.PushOp(OpEval)
		}
	default:
		panic(fmt.Sprintf(
			"unexpected binary(1) expr %s",
			bx.String()))
	}
}

func (m *Machine) doOpLor() {
	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also the result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	// set result in lv.
	if isUntyped(lv.T) {
		lv.T = rv.T
	}
	lv.SetBool(lv.GetBool() || rv.GetBool())
}

func (m *Machine) doOpLand() {
	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also the result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	// set result in lv.
	if isUntyped(lv.T) {
		lv.T = rv.T
	}
	lv.SetBool(lv.GetBool() && rv.GetBool())
}

func (m *Machine) doOpEql() {
	bx := m.PopExpr().(*BinaryExpr)

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also the result
	if debug {
		debugAssertEqualityTypes(lv.T, rv.T)
	}
	// Per-N CPU gas for BigInt equality.
	if lv.T != nil && lv.T.Kind() == BigintKind {
		m.incrCPUBigInt(lv, rv, OpCPUSlopeBigIntEql)
	}
	// set result in lv.
	res := isEql(m, lv, rv, isInterfaceCmp(bx))
	lv.T = UntypedBoolType
	lv.V = nil
	lv.SetBool(res)
}

func (m *Machine) doOpNeq() {
	bx := m.PopExpr().(*BinaryExpr)

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also the result
	if debug {
		debugAssertEqualityTypes(lv.T, rv.T)
	}

	// set result in lv.
	res := !isEql(m, lv, rv, isInterfaceCmp(bx))
	lv.T = UntypedBoolType
	lv.V = nil
	lv.SetBool(res)
}

// isInterfaceCmp reports whether either operand of bx is statically an
// interface. A true result tells isEql to apply Go's interface-comparison
// rule, under which isEql panics on an uncomparable dynamic type.
func isInterfaceCmp(bx *BinaryExpr) bool {
	return hasInterfaceStaticType(bx.Left) || hasInterfaceStaticType(bx.Right)
}

func hasInterfaceStaticType(x Expr) bool {
	if x == nil {
		return false
	}
	// cachedStaticTypeOf unwraps a single-result CallExpr's 1-element tuple,
	// so a function call returning an interface is recognized as a boundary.
	t := cachedStaticTypeOf(x)
	if t == nil {
		return false
	}
	_, ok := baseOf(t).(*InterfaceType)
	return ok
}

func (m *Machine) doOpLss() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also the result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	m.incrCPUBigInt(lv, rv, OpCPUSlopeBigIntLss)

	// set the result in lv.
	res := isLss(m, lv, rv)
	lv.T = UntypedBoolType
	lv.V = nil
	lv.SetBool(res)
}

func (m *Machine) doOpLeq() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also the result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	// set the result in lv.
	res := isLeq(m, lv, rv)
	lv.T = UntypedBoolType
	lv.V = nil
	lv.SetBool(res)
}

func (m *Machine) doOpGtr() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also the result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	// set the result in lv.
	res := isGtr(m, lv, rv)
	lv.T = UntypedBoolType
	lv.V = nil
	lv.SetBool(res)
}

func (m *Machine) doOpGeq() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also the result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	// set the result in lv.
	res := isGeq(m, lv, rv)
	lv.T = UntypedBoolType
	lv.V = nil
	lv.SetBool(res)
}

func (m *Machine) doOpAdd() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	// Gas based on operand type.
	switch lv.T.Kind() {
	case StringKind:
		// String concat charges flat CPU gas; the per-byte O(N) copy cost
		// is absorbed by alloc gas via alloc.NewString(len(lv)+len(rv))
		// in addAssign below. BenchmarkOpAdd_String_{10..100MB_10MB}
		// confirms alloc gas ≥ 3× the ns/op(pure) CPU cost across all
		// sizes on reference hardware — see cmd/calibrate/plot_fits.py
		// 'Add (string)' family plotted against sum(|A|,|B|).
		m.incrCPU(OpCPUAddString)
	case Float32Kind, Float64Kind:
		m.incrCPU(OpCPUAddFloat)
	default:
		m.incrCPU(OpCPUAddInt)
	}

	// Per-N gas for BigInt/BigDec.
	m.incrCPUBigInt(lv, rv, OpCPUSlopeBigIntAdd)
	m.incrCPUBigDec(lv, rv, OpCPUSlopeBigDecAdd)

	// add rv to lv.
	addAssign(m, lv, rv)
}

func (m *Machine) doOpSub() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	// Gas based on operand type.
	switch lv.T.Kind() {
	case Float32Kind, Float64Kind:
		m.incrCPU(OpCPUSubFloat)
	default:
		m.incrCPU(OpCPUSubInt)
	}

	m.incrCPUBigInt(lv, rv, OpCPUSlopeBigIntSub)
	m.incrCPUBigDec(lv, rv, OpCPUSlopeBigDecSub)

	// sub rv from lv.
	subAssign(m, lv, rv)
}

func (m *Machine) doOpBor() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	m.incrCPUBigInt(lv, rv, OpCPUSlopeBigIntBor)

	// lv | rv
	borAssign(m, lv, rv)
}

func (m *Machine) doOpXor() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	m.incrCPUBigInt(lv, rv, OpCPUSlopeBigIntXor)

	// lv ^ rv
	xorAssign(m, lv, rv)
}

func (m *Machine) doOpMul() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	// Gas based on operand type.
	switch lv.T.Kind() {
	case Float32Kind, Float64Kind:
		m.incrCPU(OpCPUMulFloat)
	default:
		m.incrCPU(OpCPUMulInt)
	}

	m.incrCPUBigIntQuad(lv, rv, OpCPUSlopeBigIntMulQ)
	m.incrCPUBigDecQuad(lv, rv, OpCPUSlopeBigDecMulQ)

	// lv * rv
	mulAssign(m, lv, rv)
}

func (m *Machine) doOpQuo() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	// Gas based on operand type.
	switch lv.T.Kind() {
	case Float32Kind, Float64Kind:
		m.incrCPU(OpCPUQuoFloat)
	default:
		m.incrCPU(OpCPUQuoInt)
	}

	m.incrCPUBigIntQuad(lv, rv, OpCPUSlopeBigIntQuoQ)
	m.incrCPUBigDecQuad(lv, rv, OpCPUSlopeBigDecQuoQ)

	// lv / rv
	err := quoAssign(m, lv, rv)
	if err != nil {
		panic(err)
	}
}

func (m *Machine) doOpRem() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	// Per-N gas for BigInt (quadratic, similar to Quo).
	m.incrCPUBigIntQuad(lv, rv, OpCPUSlopeBigIntRemQ)

	// lv % rv
	err := remAssign(m, lv, rv)
	if err != nil {
		panic(err)
	}
}

func (m *Machine) doOpShl() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also result
	if debug {
		if rv.T.Kind() != UintKind && !is256Kind(rv.T.Kind()) {
			panic("should not happen")
		}
	}

	// Per-N gas for BigInt Shl: charge per-kilobit of BOTH the shift amount
	// (output growth) and the current input bit width. Charging only the
	// shift amount left chained shifts undercharged — e.g.
	// 1<<10000<<10000<<... grows the operand by ~10000 bits each step (each
	// shift is within maxBigintShift, so the per-shift cap never trips) while
	// gas stayed flat, so the accumulating O(bits) copy cost was free. The
	// incrCPUBigUnary term (mirroring doOpShr) makes gas track operand size.
	if lv.T == UntypedBigintType {
		// Clamp before the multiply: rv is unvalidated here (shlAssign
		// enforces maxBigintShift only later), so an amount above
		// ~2.4e17 makes int64(rv.GetUint())*OpCPUSlopeBigIntShl wrap
		// negative and incrCPU panics "gas must not be negative"
		// instead of the real "shift amount exceeds maximum". Anything
		// over the cap panics in shlAssign regardless, so clamping
		// cannot under-charge an operation that actually runs.
		shift := min(shiftCount(rv), uint64(maxBigintShift))
		m.incrCPU(int64(shift) * OpCPUSlopeBigIntShl / 1024)
		m.incrCPUBigUnary(lv, OpCPUSlopeBigIntShl)
	}

	// lv << rv
	shlAssign(m, lv, rv)
}

func (m *Machine) doOpShr() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also result
	if debug {
		if rv.T.Kind() != UintKind && !is256Kind(rv.T.Kind()) {
			panic("should not happen")
		}
	}

	// Per-N gas for BigInt Shr: charge per-kilobit of input bit width.
	m.incrCPUBigUnary(lv, OpCPUSlopeBigIntShr)

	// lv >> rv
	shrAssign(m, lv, rv)
}

func (m *Machine) doOpBand() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	m.incrCPUBigInt(lv, rv, OpCPUSlopeBigIntBand)

	// lv & rv
	bandAssign(m, lv, rv)
}

func (m *Machine) doOpBandn() {
	m.PopExpr()

	// get right and left operands.
	rv := m.PopValue()
	lv := m.PeekValue(1) // also result
	if debug {
		debugAssertSameTypes(lv.T, rv.T)
	}

	m.incrCPUBigInt(lv, rv, OpCPUSlopeBigIntBandn)

	// lv &^ rv
	bandnAssign(m, lv, rv)
}

// ----------------------------------------
// logic functions

// isEql reports whether lv and rv are equal. viaIface is true when the
// comparison crosses an interface boundary: the operands are statically
// interface-typed, or we recursed into an interface-typed field or element.
// At such a boundary Go panics if the dynamic type is uncomparable. The check
// uses isComparable, which is itself recursive, so it fires at the boundary
// and names the dynamic type there (e.g. an enclosing struct) rather than the
// uncomparable leaf reached by deeper recursion.
//
// TODO: can be much faster.
func isEql(m *Machine, lv, rv *TypedValue, viaIface bool) bool {
	// If one is undefined, the other must be as well.
	// Fields/items are set to defaultTypedValue along the way.
	lvu := lv.IsUndefined()
	rvu := rv.IsUndefined()
	if lvu {
		return rvu
	} else if rvu {
		return false
	}
	if err := checkSame(lv.T, rv.T, ""); err != nil {
		return false
	}
	// Both sides share one dynamic type now. If we reached it through an
	// interface and it is uncomparable, Go panics naming it.
	if viaIface && !isComparable(lv.T) {
		m.Panic(typedRuntimeError(fmt.Sprintf(
			"runtime error: comparing uncomparable type %s",
			lv.T.String(),
		)))
	}
	switch lv.T.Kind() {
	case BoolKind:
		return (lv.GetBool() == rv.GetBool())
	case StringKind:
		ls := lv.GetString()
		rs := rv.GetString()
		if len(ls) != len(rs) {
			return false
		}
		// Charge gas proportional to string length, since Go's == on
		// strings is O(N).
		m.incrCPU(overflow.Mulp(int64(len(ls)), OpCPUSlopeBytesCmp))
		return ls == rs
	case IntKind:
		return (lv.GetInt() == rv.GetInt())
	case Int8Kind:
		return (lv.GetInt8() == rv.GetInt8())
	case Int16Kind:
		return (lv.GetInt16() == rv.GetInt16())
	case Int32Kind:
		return (lv.GetInt32() == rv.GetInt32())
	case Int64Kind:
		return (lv.GetInt64() == rv.GetInt64())
	case UintKind:
		return (lv.GetUint() == rv.GetUint())
	case Uint8Kind:
		return (lv.GetUint8() == rv.GetUint8())
	case Uint16Kind:
		return (lv.GetUint16() == rv.GetUint16())
	case Uint32Kind:
		return (lv.GetUint32() == rv.GetUint32())
	case Uint64Kind:
		return (lv.GetUint64() == rv.GetUint64())
	case Int256Kind, Uint256Kind:
		// Charged here rather than in doOpEql, so that comparisons of
		// arrays, structs, interface fields and switch cases pay it too.
		m.incrCPU(OpCPUEqlInt256 - OpCPUEql)
		return lv.GetBits256() == rv.GetBits256()
	case Float32Kind:
		return softfloat.Feq32(lv.GetFloat32(), rv.GetFloat32())
	case Float64Kind:
		return softfloat.Feq64(lv.GetFloat64(), rv.GetFloat64())
	case BigintKind:
		lb := lv.V.(BigintValue).V
		rb := rv.V.(BigintValue).V
		return lb.Cmp(rb) == 0
	case BigdecKind:
		return bigdecCmp(lv.V.(BigdecValue), rv.V.(BigdecValue)) == 0
	case ArrayKind:
		la := lv.V.(*ArrayValue)
		ra := rv.V.(*ArrayValue)
		at := baseOf(lv.T).(*ArrayType)
		if debug {
			if la.GetLength() != ra.GetLength() {
				panic("comparison on arrays of unequal length")
			}
			rat := baseOf(lv.T).(*ArrayType)
			if at.TypeID() != rat.TypeID() {
				panic("comparison on arrays of unequal type")
			}
		}
		// Fast path for byte arrays (Data representation).
		if la.Data != nil {
			m.incrCPU(overflow.Mulp(int64(len(la.Data)), OpCPUSlopeBytesCmp))
			return bytes.Equal(la.Data, ra.Data)
		}
		et := at.Elt
		// An interface-typed element is a fresh boundary: the recursive call
		// gets viaIface=true and checks the element's own dynamic type.
		elemIsIface := baseOf(et).Kind() == InterfaceKind
		for i := range la.GetLength() {
			m.incrCPU(OpCPUEql)
			li := la.GetElementPointer(m.Store, i, et).Deref()
			ri := ra.GetElementPointer(m.Store, i, et).Deref()
			if !isEql(m, &li, &ri, elemIsIface) {
				return false
			}
		}
		return true
	case StructKind:
		ls := lv.V.(*StructValue)
		rs := rv.V.(*StructValue)
		lt := baseOf(lv.T).(*StructType)
		if debug {
			rt := baseOf(rv.T).(*StructType)
			if lt.TypeID() != rt.TypeID() {
				panic("comparison on structs of unequal types")
			}
			if len(ls.Fields) != len(rs.Fields) {
				panic("comparison on structs of unequal size")
			}
		}
		for i := range ls.Fields {
			if lt.Fields[i].Name == blankIdentifier {
				continue
			}
			m.incrCPU(OpCPUEql)
			lf := ls.GetPointerToInt(m.Store, i).Deref()
			rf := rs.GetPointerToInt(m.Store, i).Deref()
			// An interface-typed field is a fresh boundary: the recursive call
			// gets viaIface=true and checks the field's own dynamic type.
			fieldIsIface := baseOf(lt.Fields[i].Type).Kind() == InterfaceKind
			if !isEql(m, &lf, &rf, fieldIsIface) {
				return false
			}
		}
		return true
	case InterfaceKind:
		// Dynamic types are unwrapped before reaching isEql, so T is
		// InterfaceType only when both sides have no dynamic content.
		if lv.V != nil || rv.V != nil {
			if debug {
				panic("isEql: unexpected non-nil InterfaceType (dynamic type should have been unwrapped)")
			}
			return false
		}
		return true
	case MapKind, SliceKind, FuncKind:
		// Uncomparable kinds. A via-interface comparison of these is caught by
		// the comparability check above before reaching here, so the only way
		// in is `m == nil` (one side nil), which is a legal pointer compare.
		return lv.V == rv.V
	case PointerKind:
		if lv.T != rv.T &&
			lv.T.Elem() != DataByteType &&
			lv.T.TypeID() != rv.T.TypeID() {
			return false
		}

		if lv.V != nil && rv.V != nil {
			lpv := lv.V.(PointerValue)
			rpv := rv.V.(PointerValue)
			if lpv.TV.T == DataByteType && rpv.TV.T == DataByteType {
				return *(lpv.TV) == *(rpv.TV) && lpv.Base == rpv.Base && lpv.Index == rpv.Index
			}
		}
		return lv.V == rv.V
	default:
		panic(fmt.Sprintf(
			"comparison operator == not defined for %s",
			lv.T.Kind(),
		))
	}
}

// TODO: can be much faster.
func isLss(m *Machine, lv, rv *TypedValue) bool {
	switch lv.T.Kind() {
	case StringKind:
		ls := lv.GetString()
		rs := rv.GetString()
		m.incrCPU(overflow.Mulp(int64(min(len(ls), len(rs))), OpCPUSlopeBytesCmp))
		return ls < rs
	case IntKind:
		return (lv.GetInt() < rv.GetInt())
	case Int8Kind:
		return (lv.GetInt8() < rv.GetInt8())
	case Int16Kind:
		return (lv.GetInt16() < rv.GetInt16())
	case Int32Kind:
		return (lv.GetInt32() < rv.GetInt32())
	case Int64Kind:
		return (lv.GetInt64() < rv.GetInt64())
	case UintKind:
		return (lv.GetUint() < rv.GetUint())
	case Uint8Kind:
		return (lv.GetUint8() < rv.GetUint8())
	case Uint16Kind:
		return (lv.GetUint16() < rv.GetUint16())
	case Uint32Kind:
		return (lv.GetUint32() < rv.GetUint32())
	case Uint64Kind:
		return (lv.GetUint64() < rv.GetUint64())
	case Int256Kind, Uint256Kind:
		m.incrCPU(OpCPULssInt256 - OpCPULss)
		return bits256Cmp(lv, rv) < 0
	case Float32Kind:
		return softfloat.Flt32(lv.GetFloat32(), rv.GetFloat32())
	case Float64Kind:
		return softfloat.Flt64(lv.GetFloat64(), rv.GetFloat64())
	case BigintKind:
		lb := lv.V.(BigintValue).V
		rb := rv.V.(BigintValue).V
		return lb.Cmp(rb) < 0
	case BigdecKind:
		return bigdecCmp(lv.V.(BigdecValue), rv.V.(BigdecValue)) < 0
	default:
		panic(fmt.Sprintf(
			"comparison operator < not defined for %s",
			lv.T.Kind(),
		))
	}
}

func isLeq(m *Machine, lv, rv *TypedValue) bool {
	switch lv.T.Kind() {
	case StringKind:
		ls := lv.GetString()
		rs := rv.GetString()
		m.incrCPU(overflow.Mulp(int64(min(len(ls), len(rs))), OpCPUSlopeBytesCmp))
		return ls <= rs
	case IntKind:
		return (lv.GetInt() <= rv.GetInt())
	case Int8Kind:
		return (lv.GetInt8() <= rv.GetInt8())
	case Int16Kind:
		return (lv.GetInt16() <= rv.GetInt16())
	case Int32Kind:
		return (lv.GetInt32() <= rv.GetInt32())
	case Int64Kind:
		return (lv.GetInt64() <= rv.GetInt64())
	case UintKind:
		return (lv.GetUint() <= rv.GetUint())
	case Uint8Kind:
		return (lv.GetUint8() <= rv.GetUint8())
	case Uint16Kind:
		return (lv.GetUint16() <= rv.GetUint16())
	case Uint32Kind:
		return (lv.GetUint32() <= rv.GetUint32())
	case Uint64Kind:
		return (lv.GetUint64() <= rv.GetUint64())
	case Int256Kind, Uint256Kind:
		m.incrCPU(OpCPULssInt256 - OpCPULeq)
		return bits256Cmp(lv, rv) <= 0
	case Float32Kind:
		return softfloat.Fle32(lv.GetFloat32(), rv.GetFloat32())
	case Float64Kind:
		return softfloat.Fle64(lv.GetFloat64(), rv.GetFloat64())
	case BigintKind:
		lb := lv.V.(BigintValue).V
		rb := rv.V.(BigintValue).V
		return lb.Cmp(rb) <= 0
	case BigdecKind:
		return bigdecCmp(lv.V.(BigdecValue), rv.V.(BigdecValue)) <= 0
	default:
		panic(fmt.Sprintf(
			"comparison operator <= not defined for %s",
			lv.T.Kind(),
		))
	}
}

func isGtr(m *Machine, lv, rv *TypedValue) bool {
	switch lv.T.Kind() {
	case StringKind:
		ls := lv.GetString()
		rs := rv.GetString()
		m.incrCPU(overflow.Mulp(int64(min(len(ls), len(rs))), OpCPUSlopeBytesCmp))
		return ls > rs
	case IntKind:
		return (lv.GetInt() > rv.GetInt())
	case Int8Kind:
		return (lv.GetInt8() > rv.GetInt8())
	case Int16Kind:
		return (lv.GetInt16() > rv.GetInt16())
	case Int32Kind:
		return (lv.GetInt32() > rv.GetInt32())
	case Int64Kind:
		return (lv.GetInt64() > rv.GetInt64())
	case UintKind:
		return (lv.GetUint() > rv.GetUint())
	case Uint8Kind:
		return (lv.GetUint8() > rv.GetUint8())
	case Uint16Kind:
		return (lv.GetUint16() > rv.GetUint16())
	case Uint32Kind:
		return (lv.GetUint32() > rv.GetUint32())
	case Uint64Kind:
		return (lv.GetUint64() > rv.GetUint64())
	case Int256Kind, Uint256Kind:
		m.incrCPU(OpCPULssInt256 - OpCPUGtr)
		return bits256Cmp(lv, rv) > 0
	case Float32Kind:
		return softfloat.Fgt32(lv.GetFloat32(), rv.GetFloat32())
	case Float64Kind:
		return softfloat.Fgt64(lv.GetFloat64(), rv.GetFloat64())
	case BigintKind:
		lb := lv.V.(BigintValue).V
		rb := rv.V.(BigintValue).V
		return lb.Cmp(rb) > 0
	case BigdecKind:
		return bigdecCmp(lv.V.(BigdecValue), rv.V.(BigdecValue)) > 0
	default:
		panic(fmt.Sprintf(
			"comparison operator > not defined for %s",
			lv.T.Kind(),
		))
	}
}

func isGeq(m *Machine, lv, rv *TypedValue) bool {
	switch lv.T.Kind() {
	case StringKind:
		ls := lv.GetString()
		rs := rv.GetString()
		m.incrCPU(overflow.Mulp(int64(min(len(ls), len(rs))), OpCPUSlopeBytesCmp))
		return ls >= rs
	case IntKind:
		return (lv.GetInt() >= rv.GetInt())
	case Int8Kind:
		return (lv.GetInt8() >= rv.GetInt8())
	case Int16Kind:
		return (lv.GetInt16() >= rv.GetInt16())
	case Int32Kind:
		return (lv.GetInt32() >= rv.GetInt32())
	case Int64Kind:
		return (lv.GetInt64() >= rv.GetInt64())
	case UintKind:
		return (lv.GetUint() >= rv.GetUint())
	case Uint8Kind:
		return (lv.GetUint8() >= rv.GetUint8())
	case Uint16Kind:
		return (lv.GetUint16() >= rv.GetUint16())
	case Uint32Kind:
		return (lv.GetUint32() >= rv.GetUint32())
	case Uint64Kind:
		return (lv.GetUint64() >= rv.GetUint64())
	case Int256Kind, Uint256Kind:
		m.incrCPU(OpCPULssInt256 - OpCPUGeq)
		return bits256Cmp(lv, rv) >= 0
	case Float32Kind:
		return softfloat.Fge32(lv.GetFloat32(), rv.GetFloat32())
	case Float64Kind:
		return softfloat.Fge64(lv.GetFloat64(), rv.GetFloat64())
	case BigintKind:
		lb := lv.V.(BigintValue).V
		rb := rv.V.(BigintValue).V
		return lb.Cmp(rb) >= 0
	case BigdecKind:
		return bigdecCmp(lv.V.(BigdecValue), rv.V.(BigdecValue)) >= 0
	default:
		panic(fmt.Sprintf(
			"comparison operator >= not defined for %s",
			lv.T.Kind(),
		))
	}
}

// ratOverflowBits is the size ceiling (in bits) above which we promote a
// big.Rat to a bounded big.Float representation, matching go/constant which
// switches representations past the same 4096-bit threshold.
const ratOverflowBits = 4096

// ratOverflows reports whether either component of r exceeds ratOverflowBits.
// Callers use this signal to promote to big.Float rather than reject.
func ratOverflows(r *big.Rat) bool {
	return r.Num().BitLen() > ratOverflowBits ||
		r.Denom().BitLen() > ratOverflowBits
}

// wrapRatOrPromote wraps r as a BigdecValue in rat form if it fits within
// ratOverflowBits, or promotes it to a 512-bit big.Float form otherwise.
// This mirrors go/constant's automatic switch from big.Rat to big.Float at
// the same 4096-bit threshold: extreme exponents no longer allocate massive
// integers, and huge-magnitude constants are handled the way Go handles them.
func wrapRatOrPromote(r *big.Rat) BigdecValue {
	if ratOverflows(r) {
		return BigdecValue{F: new(big.Float).SetPrec(BigdecFloatPrec).SetRat(r)}
	}
	return BigdecValue{V: r}
}

// bigdecArith runs op on two BigdecValues, staying in rat form when both
// inputs are rat-form and the result fits within ratOverflowBits, and
// promoting to 512-bit big.Float otherwise (matching go/constant).
func bigdecArith(lb, rb BigdecValue,
	ratOp func(z, x, y *big.Rat) *big.Rat,
	floatOp func(z, x, y *big.Float) *big.Float,
) BigdecValue {
	if lb.IsFloat() || rb.IsFloat() {
		z := new(big.Float).SetPrec(BigdecFloatPrec)
		return BigdecValue{F: floatOp(z, lb.AsFloat(), rb.AsFloat())}
	}
	result := ratOp(new(big.Rat), lb.V, rb.V)
	return wrapRatOrPromote(result)
}

func bigdecAdd(lb, rb BigdecValue) BigdecValue {
	return bigdecArith(lb, rb, (*big.Rat).Add, (*big.Float).Add)
}

func bigdecSub(lb, rb BigdecValue) BigdecValue {
	return bigdecArith(lb, rb, (*big.Rat).Sub, (*big.Float).Sub)
}

func bigdecMul(lb, rb BigdecValue) BigdecValue {
	return bigdecArith(lb, rb, (*big.Rat).Mul, (*big.Float).Mul)
}

func bigdecQuo(lb, rb BigdecValue) BigdecValue {
	return bigdecArith(lb, rb, (*big.Rat).Quo, (*big.Float).Quo)
}

// bigdecCmp compares lb and rb, promoting to a common form. Returns -1, 0, +1
// per the usual convention.
func bigdecCmp(lb, rb BigdecValue) int {
	if lb.IsFloat() || rb.IsFloat() {
		return lb.AsFloat().Cmp(rb.AsFloat())
	}
	return lb.V.Cmp(rb.V)
}

// parseBigdecLiteral parses a decimal or hex-float literal into a BigdecValue.
// It probes via big.ParseFloat first (cheap, bounded) so extreme magnitudes
// never allocate the giant big.Rat numerator/denominator; literals within
// ratOverflowBits stay in exact rat form.
func parseBigdecLiteral(s, kind string) BigdecValue {
	f, _, err := big.ParseFloat(s, 0, BigdecFloatPrec, big.ToNearestEven)
	if err != nil {
		panic(fmt.Sprintf("invalid %s constant: %s", kind, s))
	}
	if exp := f.MantExp(nil); exp > ratOverflowBits || exp < -ratOverflowBits {
		return BigdecValue{F: f}
	}
	r := new(big.Rat)
	if _, ok := r.SetString(s); !ok || ratOverflows(r) {
		return BigdecValue{F: f}
	}
	return BigdecValue{V: r}
}

// for doOpAdd and doOpAddAssign.
func addAssign(m *Machine, lv, rv *TypedValue) {
	// set the result in lv.
	// NOTE this block is replicated in op_assign.go
	switch baseOf(lv.T) {
	case StringType, UntypedStringType:
		lv.V = m.Alloc.NewString(lv.GetString() + rv.GetString())
	case IntType:
		lv.SetInt(lv.GetInt() + rv.GetInt())
	case Int8Type:
		lv.SetInt8(lv.GetInt8() + rv.GetInt8())
	case Int16Type:
		lv.SetInt16(lv.GetInt16() + rv.GetInt16())
	case Int32Type, UntypedRuneType:
		lv.SetInt32(lv.GetInt32() + rv.GetInt32())
	case Int64Type:
		lv.SetInt64(lv.GetInt64() + rv.GetInt64())
	case UintType:
		lv.SetUint(lv.GetUint() + rv.GetUint())
	case Uint8Type:
		lv.SetUint8(lv.GetUint8() + rv.GetUint8())
	case DataByteType:
		lv.SetDataByte(lv.GetDataByte() + rv.GetUint8())
	case Uint16Type:
		lv.SetUint16(lv.GetUint16() + rv.GetUint16())
	case Uint32Type:
		lv.SetUint32(lv.GetUint32() + rv.GetUint32())
	case Uint64Type:
		lv.SetUint64(lv.GetUint64() + rv.GetUint64())
	case Int256Type, Uint256Type:
		m.incrCPU(OpCPUAddInt256 - OpCPUAddInt)
		x, y := lv.GetBits256(), rv.GetBits256()
		var z uint256.Int
		z.Add(&x, &y)
		lv.SetBits256(m.Alloc, &z)
	case Float32Type:
		// NOTE: gno doesn't fuse *+.
		lv.SetFloat32(softfloat.Fadd32(lv.GetFloat32(), rv.GetFloat32()))
	case Float64Type:
		// NOTE: gno doesn't fuse *+.
		lv.SetFloat64(softfloat.Fadd64(lv.GetFloat64(), rv.GetFloat64()))
	case UntypedBigintType:
		lb := lv.GetBigInt()
		lb = big.NewInt(0).Add(lb, rv.GetBigInt())
		lv.V = BigintValue{V: lb}
	case UntypedBigdecType:
		lv.V = bigdecAdd(lv.GetBigDec(), rv.GetBigDec())
	default:
		panic(fmt.Sprintf(
			"operators + and += not defined for %s",
			lv.T,
		))
	}
}

// for doOpSub and doOpSubAssign.
func subAssign(m *Machine, lv, rv *TypedValue) {
	// set the result in lv.
	// NOTE this block is replicated in op_assign.go
	switch baseOf(lv.T) {
	case IntType:
		lv.SetInt(lv.GetInt() - rv.GetInt())
	case Int8Type:
		lv.SetInt8(lv.GetInt8() - rv.GetInt8())
	case Int16Type:
		lv.SetInt16(lv.GetInt16() - rv.GetInt16())
	case Int32Type, UntypedRuneType:
		lv.SetInt32(lv.GetInt32() - rv.GetInt32())
	case Int64Type:
		lv.SetInt64(lv.GetInt64() - rv.GetInt64())
	case UintType:
		lv.SetUint(lv.GetUint() - rv.GetUint())
	case Uint8Type:
		lv.SetUint8(lv.GetUint8() - rv.GetUint8())
	case DataByteType:
		lv.SetDataByte(lv.GetDataByte() - rv.GetUint8())
	case Uint16Type:
		lv.SetUint16(lv.GetUint16() - rv.GetUint16())
	case Uint32Type:
		lv.SetUint32(lv.GetUint32() - rv.GetUint32())
	case Uint64Type:
		lv.SetUint64(lv.GetUint64() - rv.GetUint64())
	case Int256Type, Uint256Type:
		m.incrCPU(OpCPUSubInt256 - OpCPUSubInt)
		x, y := lv.GetBits256(), rv.GetBits256()
		var z uint256.Int
		z.Sub(&x, &y)
		lv.SetBits256(m.Alloc, &z)
	case Float32Type:
		// NOTE: gno doesn't fuse *+.
		lv.SetFloat32(softfloat.Fsub32(lv.GetFloat32(), rv.GetFloat32()))
	case Float64Type:
		// NOTE: gno doesn't fuse *+.
		lv.SetFloat64(softfloat.Fsub64(lv.GetFloat64(), rv.GetFloat64()))
	case UntypedBigintType:
		lb := lv.GetBigInt()
		lb = big.NewInt(0).Sub(lb, rv.GetBigInt())
		lv.V = BigintValue{V: lb}
	case UntypedBigdecType:
		lv.V = bigdecSub(lv.GetBigDec(), rv.GetBigDec())
	default:
		panic(fmt.Sprintf(
			"operators - and -= not defined for %s",
			lv.T,
		))
	}
}

// for doOpMul and doOpMulAssign.
func mulAssign(m *Machine, lv, rv *TypedValue) {
	// set the result in lv.
	// NOTE this block is replicated in op_assign.go
	switch baseOf(lv.T) {
	case IntType:
		lv.SetInt(lv.GetInt() * rv.GetInt())
	case Int8Type:
		lv.SetInt8(lv.GetInt8() * rv.GetInt8())
	case Int16Type:
		lv.SetInt16(lv.GetInt16() * rv.GetInt16())
	case Int32Type, UntypedRuneType:
		lv.SetInt32(lv.GetInt32() * rv.GetInt32())
	case Int64Type:
		lv.SetInt64(lv.GetInt64() * rv.GetInt64())
	case UintType:
		lv.SetUint(lv.GetUint() * rv.GetUint())
	case Uint8Type:
		lv.SetUint8(lv.GetUint8() * rv.GetUint8())
	case DataByteType:
		lv.SetDataByte(lv.GetDataByte() * rv.GetUint8())
	case Uint16Type:
		lv.SetUint16(lv.GetUint16() * rv.GetUint16())
	case Uint32Type:
		lv.SetUint32(lv.GetUint32() * rv.GetUint32())
	case Uint64Type:
		lv.SetUint64(lv.GetUint64() * rv.GetUint64())
	case Int256Type, Uint256Type:
		m.incrCPU(OpCPUMulInt256 - OpCPUMulInt)
		x, y := lv.GetBits256(), rv.GetBits256()
		var z uint256.Int
		z.Mul(&x, &y)
		lv.SetBits256(m.Alloc, &z)
	case Float32Type:
		// NOTE: gno doesn't fuse *+.
		lv.SetFloat32(softfloat.Fmul32(lv.GetFloat32(), rv.GetFloat32()))
	case Float64Type:
		// NOTE: gno doesn't fuse *+.
		lv.SetFloat64(softfloat.Fmul64(lv.GetFloat64(), rv.GetFloat64()))
	case UntypedBigintType:
		lb := lv.GetBigInt()
		lb = big.NewInt(0).Mul(lb, rv.GetBigInt())
		lv.V = BigintValue{V: lb}
	case UntypedBigdecType:
		lv.V = bigdecMul(lv.GetBigDec(), rv.GetBigDec())
	default:
		panic(fmt.Sprintf(
			"operators * and *= not defined for %s",
			lv.T,
		))
	}
}

// for doOpQuo and doOpQuoAssign.
func quoAssign(m *Machine, lv, rv *TypedValue) *Exception {
	expt := &Exception{
		Value: typedRuntimeError("runtime error: division by zero"),
	}

	// set the result in lv.
	// NOTE this block is replicated in op_assign.go
	switch baseOf(lv.T) {
	case IntType:
		if rv.GetInt() == 0 {
			return expt
		}
		lv.SetInt(lv.GetInt() / rv.GetInt())
	case Int8Type:
		if rv.GetInt8() == 0 {
			return expt
		}
		lv.SetInt8(lv.GetInt8() / rv.GetInt8())
	case Int16Type:
		if rv.GetInt16() == 0 {
			return expt
		}
		lv.SetInt16(lv.GetInt16() / rv.GetInt16())
	case Int32Type, UntypedRuneType:
		if rv.GetInt32() == 0 {
			return expt
		}
		lv.SetInt32(lv.GetInt32() / rv.GetInt32())
	case Int64Type:
		if rv.GetInt64() == 0 {
			return expt
		}
		lv.SetInt64(lv.GetInt64() / rv.GetInt64())
	case UintType:
		if rv.GetUint() == 0 {
			return expt
		}
		lv.SetUint(lv.GetUint() / rv.GetUint())
	case Uint8Type:
		if rv.GetUint8() == 0 {
			return expt
		}
		lv.SetUint8(lv.GetUint8() / rv.GetUint8())
	case DataByteType:
		if rv.GetUint8() == 0 {
			return expt
		}
		lv.SetDataByte(lv.GetDataByte() / rv.GetUint8())
	case Uint16Type:
		if rv.GetUint16() == 0 {
			return expt
		}
		lv.SetUint16(lv.GetUint16() / rv.GetUint16())
	case Uint32Type:
		if rv.GetUint32() == 0 {
			return expt
		}
		lv.SetUint32(lv.GetUint32() / rv.GetUint32())
	case Uint64Type:
		if rv.GetUint64() == 0 {
			return expt
		}
		lv.SetUint64(lv.GetUint64() / rv.GetUint64())
	case Int256Type, Uint256Type:
		m.incrCPU(OpCPUQuoInt256 - OpCPUQuoInt)
		if rv.V == nil {
			return expt
		}
		x, y := lv.GetBits256(), rv.GetBits256()
		var z uint256.Int
		// Truncated toward zero as in Go; for int256, MinInt256 / -1
		// wraps to MinInt256 and MinInt256 % -1 is 0. y is non-zero.
		if lv.T.Kind() == Int256Kind {
			z.SDiv(&x, &y)
		} else {
			z.Div(&x, &y)
		}
		lv.SetBits256(m.Alloc, &z)
	case Float32Type:
		// NOTE: gno doesn't fuse *+.
		lv.SetFloat32(softfloat.Fdiv32(lv.GetFloat32(), rv.GetFloat32()))
	case Float64Type:
		// NOTE: gno doesn't fuse *+.
		lv.SetFloat64(softfloat.Fdiv64(lv.GetFloat64(), rv.GetFloat64()))
	case UntypedBigintType:
		if rv.GetBigInt().Sign() == 0 {
			return expt
		}
		lb := lv.GetBigInt()
		lb = big.NewInt(0).Quo(lb, rv.GetBigInt())
		lv.V = BigintValue{V: lb}
	case UntypedBigdecType:
		rb := rv.GetBigDec()
		if rb.Sign() == 0 {
			return expt
		}
		lv.V = bigdecQuo(lv.GetBigDec(), rb)
	default:
		panic(fmt.Sprintf(
			"operators / and /= not defined for %s",
			lv.T,
		))
	}

	return nil
}

// for doOpRem and doOpRemAssign.
func remAssign(m *Machine, lv, rv *TypedValue) *Exception {
	expt := &Exception{
		Value: typedRuntimeError("runtime error: division by zero"),
	}

	// set the result in lv.
	// NOTE this block is replicated in op_assign.go
	switch baseOf(lv.T) {
	case IntType:
		if rv.GetInt() == 0 {
			return expt
		}
		lv.SetInt(lv.GetInt() % rv.GetInt())
	case Int8Type:
		if rv.GetInt8() == 0 {
			return expt
		}
		lv.SetInt8(lv.GetInt8() % rv.GetInt8())
	case Int16Type:
		if rv.GetInt16() == 0 {
			return expt
		}
		lv.SetInt16(lv.GetInt16() % rv.GetInt16())
	case Int32Type, UntypedRuneType:
		if rv.GetInt32() == 0 {
			return expt
		}
		lv.SetInt32(lv.GetInt32() % rv.GetInt32())
	case Int64Type:
		if rv.GetInt64() == 0 {
			return expt
		}
		lv.SetInt64(lv.GetInt64() % rv.GetInt64())
	case UintType:
		if rv.GetUint() == 0 {
			return expt
		}
		lv.SetUint(lv.GetUint() % rv.GetUint())
	case Uint8Type:
		if rv.GetUint8() == 0 {
			return expt
		}
		lv.SetUint8(lv.GetUint8() % rv.GetUint8())
	case DataByteType:
		if rv.GetUint8() == 0 {
			return expt
		}
		lv.SetDataByte(lv.GetDataByte() % rv.GetUint8())
	case Uint16Type:
		if rv.GetUint16() == 0 {
			return expt
		}
		lv.SetUint16(lv.GetUint16() % rv.GetUint16())
	case Uint32Type:
		if rv.GetUint32() == 0 {
			return expt
		}
		lv.SetUint32(lv.GetUint32() % rv.GetUint32())
	case Uint64Type:
		if rv.GetUint64() == 0 {
			return expt
		}
		lv.SetUint64(lv.GetUint64() % rv.GetUint64())
	case Int256Type, Uint256Type:
		m.incrCPU(OpCPURemInt256 - OpCPURem)
		if rv.V == nil {
			return expt
		}
		x, y := lv.GetBits256(), rv.GetBits256()
		var z uint256.Int
		if lv.T.Kind() == Int256Kind {
			z.SMod(&x, &y)
		} else {
			z.Mod(&x, &y)
		}
		lv.SetBits256(m.Alloc, &z)
	case UntypedBigintType:
		if rv.GetBigInt().Sign() == 0 {
			return expt
		}

		lb := lv.GetBigInt()
		lb = big.NewInt(0).Rem(lb, rv.GetBigInt())
		lv.V = BigintValue{V: lb}
	default:
		panic(fmt.Sprintf(
			"operators %% and %%= not defined for %s",
			lv.T,
		))
	}

	return nil
}

// for doOpBand and doOpBandAssign.
func bandAssign(m *Machine, lv, rv *TypedValue) {
	// set the result in lv.
	// NOTE this block is replicated in op_assign.go
	switch baseOf(lv.T) {
	case IntType:
		lv.SetInt(lv.GetInt() & rv.GetInt())
	case Int8Type:
		lv.SetInt8(lv.GetInt8() & rv.GetInt8())
	case Int16Type:
		lv.SetInt16(lv.GetInt16() & rv.GetInt16())
	case Int32Type, UntypedRuneType:
		lv.SetInt32(lv.GetInt32() & rv.GetInt32())
	case Int64Type:
		lv.SetInt64(lv.GetInt64() & rv.GetInt64())
	case UintType:
		lv.SetUint(lv.GetUint() & rv.GetUint())
	case Uint8Type:
		lv.SetUint8(lv.GetUint8() & rv.GetUint8())
	case DataByteType:
		lv.SetDataByte(lv.GetDataByte() & rv.GetUint8())
	case Uint16Type:
		lv.SetUint16(lv.GetUint16() & rv.GetUint16())
	case Uint32Type:
		lv.SetUint32(lv.GetUint32() & rv.GetUint32())
	case Uint64Type:
		lv.SetUint64(lv.GetUint64() & rv.GetUint64())
	case Int256Type, Uint256Type:
		m.incrCPU(OpCPUBandInt256 - OpCPUBand)
		x, y := lv.GetBits256(), rv.GetBits256()
		var z uint256.Int
		z.And(&x, &y)
		lv.SetBits256(m.Alloc, &z)
	case UntypedBigintType:
		lb := lv.GetBigInt()
		lb = big.NewInt(0).And(lb, rv.GetBigInt())
		lv.V = BigintValue{V: lb}
	default:
		panic(fmt.Sprintf(
			"operators & and &= not defined for %s",
			lv.T,
		))
	}
}

// for doOpBandn and doOpBandnAssign.
func bandnAssign(m *Machine, lv, rv *TypedValue) {
	// set the result in lv.
	// NOTE this block is replicated in op_assign.go
	switch baseOf(lv.T) {
	case IntType:
		lv.SetInt(lv.GetInt() &^ rv.GetInt())
	case Int8Type:
		lv.SetInt8(lv.GetInt8() &^ rv.GetInt8())
	case Int16Type:
		lv.SetInt16(lv.GetInt16() &^ rv.GetInt16())
	case Int32Type, UntypedRuneType:
		lv.SetInt32(lv.GetInt32() &^ rv.GetInt32())
	case Int64Type:
		lv.SetInt64(lv.GetInt64() &^ rv.GetInt64())
	case UintType:
		lv.SetUint(lv.GetUint() &^ rv.GetUint())
	case Uint8Type:
		lv.SetUint8(lv.GetUint8() &^ rv.GetUint8())
	case DataByteType:
		lv.SetDataByte(lv.GetDataByte() &^ rv.GetUint8())
	case Uint16Type:
		lv.SetUint16(lv.GetUint16() &^ rv.GetUint16())
	case Uint32Type:
		lv.SetUint32(lv.GetUint32() &^ rv.GetUint32())
	case Uint64Type:
		lv.SetUint64(lv.GetUint64() &^ rv.GetUint64())
	case Int256Type, Uint256Type:
		m.incrCPU(OpCPUBandnInt256 - OpCPUBandn)
		x, y := lv.GetBits256(), rv.GetBits256()
		var z uint256.Int
		y.Not(&y)
		z.And(&x, &y)
		lv.SetBits256(m.Alloc, &z)
	case UntypedBigintType:
		lb := lv.GetBigInt()
		lb = big.NewInt(0).AndNot(lb, rv.GetBigInt())
		lv.V = BigintValue{V: lb}
	default:
		panic(fmt.Sprintf(
			"operators &^ and &^= not defined for %s",
			lv.T,
		))
	}
}

// for doOpBor and doOpBorAssign.
func borAssign(m *Machine, lv, rv *TypedValue) {
	// set the result in lv.
	// NOTE this block is replicated in op_assign.go
	switch baseOf(lv.T) {
	case IntType:
		lv.SetInt(lv.GetInt() | rv.GetInt())
	case Int8Type:
		lv.SetInt8(lv.GetInt8() | rv.GetInt8())
	case Int16Type:
		lv.SetInt16(lv.GetInt16() | rv.GetInt16())
	case Int32Type, UntypedRuneType:
		lv.SetInt32(lv.GetInt32() | rv.GetInt32())
	case Int64Type:
		lv.SetInt64(lv.GetInt64() | rv.GetInt64())
	case UintType:
		lv.SetUint(lv.GetUint() | rv.GetUint())
	case Uint8Type:
		lv.SetUint8(lv.GetUint8() | rv.GetUint8())
	case DataByteType:
		lv.SetDataByte(lv.GetDataByte() | rv.GetUint8())
	case Uint16Type:
		lv.SetUint16(lv.GetUint16() | rv.GetUint16())
	case Uint32Type:
		lv.SetUint32(lv.GetUint32() | rv.GetUint32())
	case Uint64Type:
		lv.SetUint64(lv.GetUint64() | rv.GetUint64())
	case Int256Type, Uint256Type:
		m.incrCPU(OpCPUBorInt256 - OpCPUBor)
		x, y := lv.GetBits256(), rv.GetBits256()
		var z uint256.Int
		z.Or(&x, &y)
		lv.SetBits256(m.Alloc, &z)
	case UntypedBigintType:
		lb := lv.GetBigInt()
		lb = big.NewInt(0).Or(lb, rv.GetBigInt())
		lv.V = BigintValue{V: lb}
	default:
		panic(fmt.Sprintf(
			"operators | and |= not defined for %s",
			lv.T,
		))
	}
}

// for doOpXor and doOpXorAssign.
func xorAssign(m *Machine, lv, rv *TypedValue) {
	// set the result in lv.
	// NOTE this block is replicated in op_assign.go
	switch baseOf(lv.T) {
	case IntType:
		lv.SetInt(lv.GetInt() ^ rv.GetInt())
	case Int8Type:
		lv.SetInt8(lv.GetInt8() ^ rv.GetInt8())
	case Int16Type:
		lv.SetInt16(lv.GetInt16() ^ rv.GetInt16())
	case Int32Type, UntypedRuneType:
		lv.SetInt32(lv.GetInt32() ^ rv.GetInt32())
	case Int64Type:
		lv.SetInt64(lv.GetInt64() ^ rv.GetInt64())
	case UintType:
		lv.SetUint(lv.GetUint() ^ rv.GetUint())
	case Uint8Type:
		lv.SetUint8(lv.GetUint8() ^ rv.GetUint8())
	case DataByteType:
		lv.SetDataByte(lv.GetDataByte() ^ rv.GetUint8())
	case Uint16Type:
		lv.SetUint16(lv.GetUint16() ^ rv.GetUint16())
	case Uint32Type:
		lv.SetUint32(lv.GetUint32() ^ rv.GetUint32())
	case Uint64Type:
		lv.SetUint64(lv.GetUint64() ^ rv.GetUint64())
	case Int256Type, Uint256Type:
		m.incrCPU(OpCPUXorInt256 - OpCPUXor)
		x, y := lv.GetBits256(), rv.GetBits256()
		var z uint256.Int
		z.Xor(&x, &y)
		lv.SetBits256(m.Alloc, &z)
	case UntypedBigintType:
		lb := lv.GetBigInt()
		lb = big.NewInt(0).Xor(lb, rv.GetBigInt())
		lv.V = BigintValue{V: lb}
	default:
		panic(fmt.Sprintf(
			"operators ^ and ^= not defined for %s",
			lv.T,
		))
	}
}

// maxBigintShift caps shift amounts for UntypedBigintType to prevent
// DoS via huge allocations (e.g., 1 << 1_000_000_000).
const maxBigintShift = 10000

// shlCheckOverflow panics with "constant overflows" if val << shift > maxVal.
// For shifts larger than 64, any non-zero value overflows any fixed-width
// integer type, avoiding expensive big.Int computation.
func shlCheckOverflow(val *big.Int, shift uint64, maxVal *big.Int) {
	if val.Sign() == 0 {
		return // 0 << anything = 0
	}
	if shift > 64 || new(big.Int).Lsh(val, uint(shift)).Cmp(maxVal) == 1 {
		panic(`constant overflows`)
	}
}

// shrCheckOverflow panics with "constant overflows" if val >> shift > maxVal.
func shrCheckOverflow(val *big.Int, shift uint64, maxVal *big.Int) {
	r := new(big.Int).Rsh(val, uint(shift))
	if r.Cmp(maxVal) == 1 {
		panic(`constant overflows`)
	}
}

// for doOpShl and doOpShlAssign.
func shlAssign(m *Machine, lv, rv *TypedValue) {
	if rv.Sign() < 0 {
		// The surcharge is otherwise charged in the 256-bit case below,
		// which a negative count never reaches.
		if is256Kind(lv.T.Kind()) {
			m.incrCPU(OpCPUShlInt256 - OpCPUShl)
		}
		m.Panic(typedRuntimeError(fmt.Sprintf("runtime error: negative shift amount: %v", rv)))
	}

	// doOpShlAssign keeps the count's own integer type, whose N may hold
	// stale high bytes from a narrowing conversion: convert, don't read raw.
	// Only after the sign check, as converting wraps a negative count.
	// No allocation occurs, so pass a nil allocator. A 256-bit count lives
	// in V, not N, and shiftCount saturates it instead.
	if !is256Kind(rv.T.Kind()) {
		ConvertTo(nil, nil, rv, UintType, false)
	}
	shift := shiftCount(rv)

	// set the result in lv.
	// NOTE: baseOf(rv.T) is UintType, or a 256-bit kind (see shiftCount).
	switch baseOf(lv.T) {
	case IntType:
		if m.Stage == StagePre {
			shlCheckOverflow(big.NewInt(lv.GetInt()), shift, big.NewInt(math.MaxInt))
		}
		lv.SetInt(lv.GetInt() << shift)
	case Int8Type:
		if m.Stage == StagePre {
			shlCheckOverflow(big.NewInt(int64(lv.GetInt8())), shift, big.NewInt(math.MaxInt8))
		}
		lv.SetInt8(lv.GetInt8() << shift)
	case Int16Type:
		if m.Stage == StagePre {
			shlCheckOverflow(big.NewInt(int64(lv.GetInt16())), shift, big.NewInt(math.MaxInt16))
		}
		lv.SetInt16(lv.GetInt16() << shift)
	case Int32Type, UntypedRuneType:
		if m.Stage == StagePre {
			shlCheckOverflow(big.NewInt(int64(lv.GetInt32())), shift, big.NewInt(math.MaxInt32))
		}
		lv.SetInt32(lv.GetInt32() << shift)
	case Int64Type:
		if m.Stage == StagePre {
			shlCheckOverflow(big.NewInt(lv.GetInt64()), shift, big.NewInt(math.MaxInt64))
		}
		lv.SetInt64(lv.GetInt64() << shift)
	case UintType:
		if m.Stage == StagePre {
			shlCheckOverflow(new(big.Int).SetUint64(lv.GetUint()), shift, new(big.Int).SetUint64(math.MaxUint))
		}
		lv.SetUint(lv.GetUint() << shift)
	case Uint8Type:
		if m.Stage == StagePre {
			shlCheckOverflow(new(big.Int).SetUint64(uint64(lv.GetUint8())), shift, big.NewInt(math.MaxUint8))
		}
		lv.SetUint8(lv.GetUint8() << shift)
	case DataByteType:
		if m.Stage == StagePre {
			shlCheckOverflow(new(big.Int).SetUint64(uint64(lv.GetDataByte())), shift, big.NewInt(math.MaxUint8))
		}
		lv.SetDataByte(lv.GetDataByte() << shift)
	case Uint16Type:
		if m.Stage == StagePre {
			shlCheckOverflow(new(big.Int).SetUint64(uint64(lv.GetUint16())), shift, big.NewInt(math.MaxUint16))
		}
		lv.SetUint16(lv.GetUint16() << shift)
	case Uint32Type:
		if m.Stage == StagePre {
			shlCheckOverflow(new(big.Int).SetUint64(uint64(lv.GetUint32())), shift, big.NewInt(math.MaxUint32))
		}
		lv.SetUint32(lv.GetUint32() << shift)
	case Uint64Type:
		if m.Stage == StagePre {
			shlCheckOverflow(new(big.Int).SetUint64(lv.GetUint64()), shift, new(big.Int).SetUint64(math.MaxUint64))
		}
		lv.SetUint64(lv.GetUint64() << shift)
	case Int256Type, Uint256Type:
		m.incrCPU(OpCPUShlInt256 - OpCPUShl)
		if m.Stage == StagePre {
			shl256CheckOverflow(lv, shift)
		}
		bits256Shl(m.Alloc, lv, shift)
	case UntypedBigintType:
		if shift > maxBigintShift {
			panic(fmt.Sprintf(
				"shift amount %d exceeds maximum %d",
				shift, maxBigintShift,
			))
		}
		lb := lv.GetBigInt()
		lb = new(big.Int).Lsh(lb, uint(shift))
		lv.V = BigintValue{V: lb}
	default:
		panic(fmt.Sprintf(
			"operators << and <<= not defined for %s",
			lv.T,
		))
	}
}

// for doOpShr and doOpShrAssign.
func shrAssign(m *Machine, lv, rv *TypedValue) {
	if rv.Sign() < 0 {
		// The surcharge is otherwise charged in the 256-bit case below,
		// which a negative count never reaches.
		if is256Kind(lv.T.Kind()) {
			m.incrCPU(OpCPUShrInt256 - OpCPUShr)
		}
		m.Panic(typedRuntimeError(fmt.Sprintf("runtime error: negative shift amount: %v", rv)))
	}

	// See shlAssign: doOpShrAssign keeps the count's own integer type.
	if !is256Kind(rv.T.Kind()) {
		ConvertTo(nil, nil, rv, UintType, false)
	}
	shift := shiftCount(rv)

	// set the result in lv.
	// NOTE: baseOf(rv.T) is UintType, or a 256-bit kind (see shiftCount).
	switch baseOf(lv.T) {
	case IntType:
		if m.Stage == StagePre {
			shrCheckOverflow(big.NewInt(lv.GetInt()), shift, big.NewInt(math.MaxInt))
		}
		lv.SetInt(lv.GetInt() >> shift)
	case Int8Type:
		if m.Stage == StagePre {
			shrCheckOverflow(big.NewInt(int64(lv.GetInt8())), shift, big.NewInt(math.MaxInt8))
		}
		lv.SetInt8(lv.GetInt8() >> shift)
	case Int16Type:
		if m.Stage == StagePre {
			shrCheckOverflow(big.NewInt(int64(lv.GetInt16())), shift, big.NewInt(math.MaxInt16))
		}
		lv.SetInt16(lv.GetInt16() >> shift)
	case Int32Type, UntypedRuneType:
		if m.Stage == StagePre {
			shrCheckOverflow(big.NewInt(int64(lv.GetInt32())), shift, big.NewInt(math.MaxInt32))
		}
		lv.SetInt32(lv.GetInt32() >> shift)
	case Int64Type:
		if m.Stage == StagePre {
			shrCheckOverflow(big.NewInt(lv.GetInt64()), shift, big.NewInt(math.MaxInt64))
		}
		lv.SetInt64(lv.GetInt64() >> shift)
	case UintType:
		if m.Stage == StagePre {
			shrCheckOverflow(new(big.Int).SetUint64(lv.GetUint()), shift, new(big.Int).SetUint64(math.MaxUint))
		}
		lv.SetUint(lv.GetUint() >> shift)
	case Uint8Type:
		if m.Stage == StagePre {
			shrCheckOverflow(new(big.Int).SetUint64(uint64(lv.GetUint8())), shift, big.NewInt(math.MaxUint8))
		}
		lv.SetUint8(lv.GetUint8() >> shift)
	case DataByteType:
		if m.Stage == StagePre {
			shrCheckOverflow(new(big.Int).SetUint64(uint64(lv.GetDataByte())), shift, big.NewInt(math.MaxUint8))
		}
		lv.SetDataByte(lv.GetDataByte() >> shift)
	case Uint16Type:
		if m.Stage == StagePre {
			shrCheckOverflow(new(big.Int).SetUint64(uint64(lv.GetUint16())), shift, big.NewInt(math.MaxUint16))
		}
		lv.SetUint16(lv.GetUint16() >> shift)
	case Uint32Type:
		if m.Stage == StagePre {
			shrCheckOverflow(new(big.Int).SetUint64(uint64(lv.GetUint32())), shift, big.NewInt(math.MaxUint32))
		}
		lv.SetUint32(lv.GetUint32() >> shift)
	case Uint64Type:
		if m.Stage == StagePre {
			shrCheckOverflow(new(big.Int).SetUint64(lv.GetUint64()), shift, new(big.Int).SetUint64(math.MaxUint64))
		}
		lv.SetUint64(lv.GetUint64() >> shift)
	case Int256Type, Uint256Type:
		m.incrCPU(OpCPUShrInt256 - OpCPUShr)
		bits256Shr(m.Alloc, lv, shift)
	case UntypedBigintType:
		lb := lv.GetBigInt()
		lb = new(big.Int).Rsh(lb, uint(shift))
		lv.V = BigintValue{V: lb}
	default:
		panic(fmt.Sprintf(
			"operators >> and >>= not defined for %s",
			lv.T,
		))
	}
}
