package gnolang

import (
	"fmt"
	"go/constant"
	"go/token"
	"math"
	"math/big"
	"strings"
	"testing"
)

// typedIntOps are the operators typedConstOverflow folds exactly.
var typedIntOps = []Word{ADD, SUB, MUL, QUO, SHL, SHR}

// TestTypedIntFoldMatchesMachine is the property the double evaluation
// relies on. For every int8 and uint8 pair and each operator, the exact
// result fits the type if and only if the checker accepts it, and an
// accepted value equals the fold the machine still performs.
func TestTypedIntFoldMatchesMachine(t *testing.T) {
	t.Parallel()

	for _, base := range []PrimitiveType{Int8Type, Uint8Type} {
		t.Run(base.String(), func(t *testing.T) {
			t.Parallel()
			lb := new(big.Int)
			rb := new(big.Int)
			for a := 0; a < 256; a++ {
				setWidth(lb, base, uint64(a))
				checkTypedIntNeg(t, base, lb)
				for b := 0; b < 256; b++ {
					setWidth(rb, base, uint64(b))
					for _, op := range typedIntOps {
						checkTypedIntFold(t, op, base, lb, rb)
					}
				}
			}
		})
	}
}

// TestTypedIntFoldEdges covers the 64-bit boundaries the int8 sweep
// cannot reach: negation and division of the most negative value, and
// a shift that lands on the last representable bit.
func TestTypedIntFoldEdges(t *testing.T) {
	t.Parallel()

	min64 := big.NewInt(math.MinInt64)
	checkTypedIntNeg(t, Int64Type, min64)
	checkTypedIntNeg(t, IntType, min64)
	checkTypedIntNeg(t, Int64Type, big.NewInt(math.MinInt64+1))
	checkTypedIntFold(t, QUO, Int64Type, min64, big.NewInt(-1))
	checkTypedIntFold(t, QUO, Int64Type, big.NewInt(math.MinInt64+1), big.NewInt(-1))
	checkTypedIntFold(t, SHL, Int64Type, big.NewInt(1), big.NewInt(62))
	checkTypedIntFold(t, SHL, Int64Type, big.NewInt(1), big.NewInt(63))
	checkTypedIntFold(t, SHL, IntType, big.NewInt(1), big.NewInt(62))
	checkTypedIntFold(t, MUL, IntType, big.NewInt(1<<62), big.NewInt(2))

	maxU := new(big.Int).SetUint64(math.MaxUint64)
	checkTypedIntNeg(t, Uint64Type, maxU)
	checkTypedIntNeg(t, Uint64Type, big.NewInt(0))
	checkTypedIntFold(t, SUB, Uint64Type, big.NewInt(8), big.NewInt(40))
	checkTypedIntFold(t, ADD, Uint64Type, maxU, big.NewInt(1))
	checkTypedIntFold(t, SHL, Uint64Type, big.NewInt(1), big.NewInt(63))
	checkTypedIntFold(t, SHL, Uint64Type, big.NewInt(1), big.NewInt(64))
}

// FuzzTypedInt64FoldMatchesMachine extends the int8 property to int64
// and the platform int. go test runs the seeds; -fuzz explores further.
func FuzzTypedInt64FoldMatchesMachine(f *testing.F) {
	f.Add(int64(1)<<62, int64(2), byte(2))
	f.Add(int64(math.MinInt64), int64(-1), byte(3))
	f.Add(int64(math.MinInt64+1), int64(-1), byte(3))
	f.Add(int64(1), int64(62), byte(4))
	f.Add(int64(1), int64(63), byte(4))
	f.Add(int64(-1), int64(10), byte(5))
	f.Add(int64(100), int64(27), byte(0))
	f.Fuzz(func(t *testing.T, a, b int64, opi byte) {
		op := typedIntOps[int(opi)%len(typedIntOps)]
		lb := big.NewInt(a)
		rb := big.NewInt(b)
		checkTypedIntFold(t, op, Int64Type, lb, rb)
		checkTypedIntFold(t, op, IntType, lb, rb)
	})
}

// FuzzTypedUint64FoldMatchesMachine is the unsigned half of the fuzz.
func FuzzTypedUint64FoldMatchesMachine(f *testing.F) {
	f.Add(uint64(8), uint64(40), byte(1))
	f.Add(uint64(math.MaxUint64), uint64(1), byte(0))
	f.Add(uint64(1), uint64(63), byte(4))
	f.Add(uint64(1), uint64(64), byte(4))
	f.Add(uint64(0), uint64(100), byte(5))
	f.Fuzz(func(t *testing.T, a, b uint64, opi byte) {
		op := typedIntOps[int(opi)%len(typedIntOps)]
		lb := new(big.Int).SetUint64(a)
		rb := new(big.Int).SetUint64(b)
		checkTypedIntFold(t, op, Uint64Type, lb, rb)
		checkTypedIntFold(t, op, UintType, lb, rb)
	})
}

func checkTypedIntFold(t *testing.T, op Word, base PrimitiveType, lb, rb *big.Int) {
	t.Helper()
	res, ok := exactTypedInt(op, lb, rb, base)
	_, over := typedConstOverflow(intConstBinary(op, base, lb, rb))
	if !ok {
		if over {
			t.Fatalf("%s %s %s %s: checker flagged a case it does not own", base, lb, op.TokenString(), rb)
		}
		return
	}
	fits := intFits(res, base)
	if fits == over {
		t.Fatalf("%s %s %s %s = %s: fits=%v over=%v", base, lb, op.TokenString(), rb, res, fits, over)
	}
	if !fits {
		return
	}
	got, err := machineIntFold(op, base, lb, rb)
	if err != nil || got.Cmp(res) != 0 {
		t.Fatalf("%s %s %s %s: machine %v (%v), exact %s", base, lb, op.TokenString(), rb, got, err, res)
	}
}

func checkTypedIntNeg(t *testing.T, base PrimitiveType, v *big.Int) {
	t.Helper()
	res := new(big.Int).Neg(v)
	_, over := typedConstOverflow(intConstUnary(base, v))
	fits := intFits(res, base)
	if fits == over {
		t.Fatalf("-%s %s = %s: fits=%v over=%v", base, v, res, fits, over)
	}
	if !fits {
		return
	}
	got := machineIntNeg(base, v)
	if got.Cmp(res) != 0 {
		t.Fatalf("-%s %s: machine %s, exact %s", base, v, got, res)
	}
}

func setWidth(z *big.Int, base PrimitiveType, bits uint64) {
	switch base {
	case Int8Type:
		z.SetInt64(int64(int8(bits)))
	case Int16Type:
		z.SetInt64(int64(int16(bits)))
	case Int32Type:
		z.SetInt64(int64(int32(bits)))
	case Int64Type, IntType:
		z.SetInt64(int64(bits))
	case Uint8Type:
		z.SetUint64(uint64(uint8(bits)))
	case Uint16Type:
		z.SetUint64(uint64(uint16(bits)))
	case Uint32Type:
		z.SetUint64(uint64(uint32(bits)))
	case Uint64Type, UintType:
		z.SetUint64(bits)
	default:
		panic(base)
	}
}

func setTypedInt(base PrimitiveType, v *big.Int) TypedValue {
	tv := TypedValue{T: base}
	switch base {
	case Int8Type:
		tv.SetInt8(int8(v.Int64()))
	case Int16Type:
		tv.SetInt16(int16(v.Int64()))
	case Int32Type:
		tv.SetInt32(int32(v.Int64()))
	case Int64Type:
		tv.SetInt64(v.Int64())
	case IntType:
		tv.SetInt(v.Int64())
	case Uint8Type:
		tv.SetUint8(uint8(v.Uint64()))
	case Uint16Type:
		tv.SetUint16(uint16(v.Uint64()))
	case Uint32Type:
		tv.SetUint32(uint32(v.Uint64()))
	case Uint64Type:
		tv.SetUint64(v.Uint64())
	case UintType:
		tv.SetUint(v.Uint64())
	default:
		panic(base)
	}
	return tv
}

func intConstBinary(op Word, base PrimitiveType, lb, rb *big.Int) *BinaryExpr {
	return &BinaryExpr{
		Left:  &ConstExpr{Source: &NameExpr{Name: "a"}, TypedValue: setTypedInt(base, lb)},
		Op:    op,
		Right: &ConstExpr{Source: &NameExpr{Name: "b"}, TypedValue: setTypedInt(base, rb)},
	}
}

func intConstUnary(base PrimitiveType, v *big.Int) *UnaryExpr {
	return &UnaryExpr{
		X:  &ConstExpr{Source: &NameExpr{Name: "a"}, TypedValue: setTypedInt(base, v)},
		Op: SUB,
	}
}

// machineIntFold is the StagePre fold evalConst still runs for a value
// this checker accepted.
func machineIntFold(op Word, base PrimitiveType, lb, rb *big.Int) (got *big.Int, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	lv := setTypedInt(base, lb)
	switch op {
	case ADD:
		rv := setTypedInt(base, rb)
		addAssign(nil, &lv, &rv)
	case SUB:
		rv := setTypedInt(base, rb)
		subAssign(&lv, &rv)
	case MUL:
		rv := setTypedInt(base, rb)
		mulAssign(&lv, &rv)
	case QUO:
		rv := setTypedInt(base, rb)
		if qerr := quoAssign(&lv, &rv); qerr != nil {
			return nil, fmt.Errorf("quo: %v", qerr)
		}
	case SHL, SHR:
		if rb.Sign() < 0 || !rb.IsUint64() {
			return nil, fmt.Errorf("shift count %s", rb)
		}
		rv := TypedValue{T: UintType}
		rv.SetUint(rb.Uint64())
		m := &Machine{Stage: StagePre}
		if op == SHL {
			shlAssign(m, &lv, &rv)
		} else {
			shrAssign(m, &lv, &rv)
		}
	default:
		return nil, fmt.Errorf("op %s", op.TokenString())
	}
	got, ok := integerConstBig(&lv)
	if !ok {
		return nil, fmt.Errorf("unreadable result")
	}
	return got, nil
}

func machineIntNeg(base PrimitiveType, v *big.Int) *big.Int {
	tv := setTypedInt(base, v)
	switch base {
	case Int8Type:
		tv.SetInt8(-tv.GetInt8())
	case Int16Type:
		tv.SetInt16(-tv.GetInt16())
	case Int32Type:
		tv.SetInt32(-tv.GetInt32())
	case Int64Type:
		tv.SetInt64(-tv.GetInt64())
	case IntType:
		tv.SetInt(-tv.GetInt())
	case Uint8Type:
		tv.SetUint8(-tv.GetUint8())
	case Uint16Type:
		tv.SetUint16(-tv.GetUint16())
	case Uint32Type:
		tv.SetUint32(-tv.GetUint32())
	case Uint64Type:
		tv.SetUint64(-tv.GetUint64())
	case UintType:
		tv.SetUint(-tv.GetUint())
	default:
		panic(base)
	}
	got, _ := integerConstBig(&tv)
	return got
}

func TestTypedFloatConstOverflow(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		base PrimitiveType
		op   Word
		a, b float64
		over bool
	}{
		{name: "f32mul", base: Float32Type, op: MUL, a: 3.4e38, b: 10, over: true},
		{name: "f32mulneg", base: Float32Type, op: MUL, a: -3.4e38, b: 10, over: true},
		{name: "f32add", base: Float32Type, op: ADD, a: 3e38, b: 3e38, over: true},
		{name: "f32mul2", base: Float32Type, op: MUL, a: 3.4e38, b: 2, over: true},
		{name: "f32quo", base: Float32Type, op: QUO, a: 1e30, b: 1e-30, over: true},
		{name: "f64sq", base: Float64Type, op: MUL, a: 1e300, b: 1e300, over: true},
		{name: "f64mul", base: Float64Type, op: MUL, a: 1e308, b: 10, over: true},
		{name: "f32ok", base: Float32Type, op: MUL, a: 2, b: 3, over: false},
		{name: "f64ok", base: Float64Type, op: ADD, a: 1.25, b: 1.25, over: false},
		{name: "f32div0", base: Float32Type, op: QUO, a: 1, b: 0, over: false},
		{name: "f32near", base: Float32Type, op: MUL, a: 3.4e38, b: 1, over: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			msg, over := typedConstOverflow(floatConstBinary(tc.base, tc.base, tc.op, tc.a, tc.b))
			if over != tc.over {
				t.Fatalf("over=%v msg=%q", over, msg)
			}
			if !tc.over {
				return
			}
			want := goFloatString(tc.base, tc.op, tc.a, tc.b)
			if !strings.Contains(msg, "constant "+want+" ") {
				t.Fatalf("msg %q, go/constant %q", msg, want)
			}
		})
	}

	t.Run("named", func(t *testing.T) {
		t.Parallel()
		named := &DeclaredType{Name: "F", Base: Float32Type}
		msg, over := typedConstOverflow(floatConstBinary(named, Float32Type, MUL, 3.4e38, 2))
		if !over {
			t.Fatal("expected overflow")
		}
		want := goFloatString(Float32Type, MUL, 3.4e38, 2)
		got := "f * g (constant " + want + " of float32 type F) overflows float32"
		if msg != got {
			t.Fatalf("msg %q, want %q", msg, got)
		}
	})
}

func floatConstBinary(left Type, base PrimitiveType, op Word, a, b float64) *BinaryExpr {
	return &BinaryExpr{
		Left:  &ConstExpr{Source: &NameExpr{Name: "f"}, TypedValue: floatTV(left, base, a)},
		Op:    op,
		Right: &ConstExpr{Source: &NameExpr{Name: "g"}, TypedValue: floatTV(base, base, b)},
	}
}

func floatTV(t Type, base PrimitiveType, v float64) TypedValue {
	tv := TypedValue{T: t}
	switch base {
	case Float32Type:
		tv.SetFloat32(math.Float32bits(float32(v)))
	case Float64Type:
		tv.SetFloat64(math.Float64bits(v))
	default:
		panic(base)
	}
	return tv
}

func goFloatString(base PrimitiveType, op Word, a, b float64) string {
	var tok token.Token
	switch op {
	case ADD:
		tok = token.ADD
	case SUB:
		tok = token.SUB
	case MUL:
		tok = token.MUL
	case QUO:
		tok = token.QUO
	default:
		panic(op)
	}
	return constant.BinaryOp(goFloat(base, a), tok, goFloat(base, b)).String()
}

func goFloat(base PrimitiveType, v float64) constant.Value {
	if base == Float32Type {
		v = float64(float32(v))
	}
	return constant.MakeFloat64(v)
}
