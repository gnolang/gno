package u256

import (
	"encoding/binary"
	"math/big"
	"math/bits"
)

func Mul(x, y [4]uint64) ([4]uint64, bool) {
	p := umul(x, y)
	return [4]uint64{p[0], p[1], p[2], p[3]}, p[4]|p[5]|p[6]|p[7] != 0
}

func DivMod(x, y [4]uint64) (q, r [4]uint64) {
	if y == ([4]uint64{}) {
		return q, r
	}
	bq, br := new(big.Int).QuoRem(toBig(x[:]), toBig(y[:]), new(big.Int))
	return fromBig(bq), fromBig(br)
}

func MulMod(x, y, m [4]uint64) [4]uint64 {
	if m == ([4]uint64{}) {
		return [4]uint64{}
	}
	p := umul(x, y)
	return fromBig(new(big.Int).Rem(toBig(p[:]), toBig(m[:])))
}

func MulDiv(x, y, d [4]uint64) (q [4]uint64, inexact, overflow bool) {
	if d == ([4]uint64{}) {
		return q, false, true
	}
	p := umul(x, y)
	bq, br := new(big.Int).QuoRem(toBig(p[:]), toBig(d[:]), new(big.Int))
	if bq.BitLen() > 256 {
		return q, br.Sign() != 0, true
	}
	return fromBig(bq), br.Sign() != 0, false
}

// umul returns the full 512-bit product of x and y, least significant first.
func umul(x, y [4]uint64) (p [8]uint64) {
	for i := 0; i < 4; i++ {
		var carry uint64
		for j := 0; j < 4; j++ {
			hi, lo := bits.Mul64(x[i], y[j])
			lo, c := bits.Add64(lo, p[i+j], 0)
			hi += c
			lo, c = bits.Add64(lo, carry, 0)
			hi += c
			p[i+j] = lo
			carry = hi
		}
		p[i+4] = carry
	}
	return p
}

func toBig(limbs []uint64) *big.Int {
	buf := make([]byte, 8*len(limbs))
	for i, w := range limbs {
		binary.BigEndian.PutUint64(buf[len(buf)-8*(i+1):], w)
	}
	return new(big.Int).SetBytes(buf)
}

// fromBig converts b, which callers keep below 2^256, back to limbs.
func fromBig(b *big.Int) (z [4]uint64) {
	var buf [32]byte
	b.FillBytes(buf[:])
	for i := range z {
		z[i] = binary.BigEndian.Uint64(buf[24-8*i:])
	}
	return z
}
