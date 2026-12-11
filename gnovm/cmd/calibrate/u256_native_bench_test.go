package calibrate

import (
	"testing"

	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
)

// math/u256 natives. Operands are fixed-size, so each row is flat; the
// shapes below cover the slow paths (full-width operands, a one-limb
// divisor under a 512-bit product, a 512-bit product over a 3-limb divisor)
// and the row takes the slowest.

var (
	u256Full  = [4]uint64{0xfedcba9876543210, 0x0123456789abcdef, 0xdeadbeefcafebabe, 0x7fffffffffffffff}
	u256Half  = [4]uint64{0x0123456789abcdef, 0xfedcba9876543210, 0, 0}
	u256Small = [4]uint64{0x00000000fffffffb, 0, 0, 0}
	u256Max   = [4]uint64{^uint64(0), ^uint64(0), ^uint64(0), ^uint64(0)}
	u256Mid3  = [4]uint64{^uint64(0), ^uint64(0), 0x8000000000000001, 0}
)

func benchU256(b *testing.B, fn gno.Name, nReturns int, args ...[4]uint64) {
	b.Helper()
	m := newDispatchMachine(len(args))
	for i, a := range args {
		setBlockValueFromGo(m, i, a)
	}
	h := &dispatchHarness{m: m, wrapper: resolveWrapper(b, "math/u256", fn), nReturns: nReturns}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.call()
	}
}

func BenchmarkNative_U256_Mul_Full(b *testing.B) { benchU256(b, "Mul", 2, u256Full, u256Full) }
func BenchmarkNative_U256_DivMod_Full(b *testing.B) {
	benchU256(b, "DivMod", 2, u256Full, u256Half)
}
func BenchmarkNative_U256_DivMod_Small(b *testing.B) {
	benchU256(b, "DivMod", 2, u256Full, u256Small)
}
func BenchmarkNative_U256_MulMod_Full(b *testing.B) {
	benchU256(b, "MulMod", 1, u256Full, u256Full, u256Half)
}
func BenchmarkNative_U256_MulMod_Small(b *testing.B) {
	benchU256(b, "MulMod", 1, u256Full, u256Full, u256Small)
}
func BenchmarkNative_U256_MulDiv_Full(b *testing.B) {
	benchU256(b, "MulDiv", 3, u256Half, u256Half, u256Full)
}
func BenchmarkNative_U256_MulDiv_Small(b *testing.B) {
	benchU256(b, "MulDiv", 3, u256Full, u256Full, u256Small)
}
func BenchmarkNative_U256_MulDiv_Wide(b *testing.B) {
	benchU256(b, "MulDiv", 3, u256Max, u256Max, u256Mid3)
}
