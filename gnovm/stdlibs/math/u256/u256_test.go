package u256

import (
	"math/big"
	"math/rand"
	"testing"
)

func randLimbs(r *rand.Rand) (z [4]uint64) {
	n := r.Intn(5) // vary width so small and full-size values both appear
	for i := 0; i < n; i++ {
		z[i] = r.Uint64()
	}
	return z
}

func TestAgainstBig(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	two256 := new(big.Int).Lsh(big.NewInt(1), 256)
	for i := 0; i < 20000; i++ {
		x, y, d := randLimbs(r), randLimbs(r), randLimbs(r)
		bx, by, bd := toBig(x[:]), toBig(y[:]), toBig(d[:])
		prod := new(big.Int).Mul(bx, by)

		z, of := Mul(x, y)
		if toBig(z[:]).Cmp(new(big.Int).Mod(prod, two256)) != 0 || of != (prod.Cmp(two256) >= 0) {
			t.Fatalf("Mul(%v,%v)", x, y)
		}
		if bd.Sign() == 0 {
			if q, _, of := MulDiv(x, y, d); !of || q != ([4]uint64{}) {
				t.Fatalf("MulDiv by zero")
			}
			continue
		}
		q, rem := DivMod(x, d)
		if toBig(q[:]).Cmp(new(big.Int).Quo(bx, bd)) != 0 || toBig(rem[:]).Cmp(new(big.Int).Rem(bx, bd)) != 0 {
			t.Fatalf("DivMod(%v,%v)", x, d)
		}
		if m := MulMod(x, y, d); toBig(m[:]).Cmp(new(big.Int).Rem(prod, bd)) != 0 {
			t.Fatalf("MulMod(%v,%v,%v)", x, y, d)
		}
		wq, wr := new(big.Int).QuoRem(prod, bd, new(big.Int))
		q, inexact, of := MulDiv(x, y, d)
		if of != (wq.Cmp(two256) >= 0) || inexact != (wr.Sign() != 0) || (!of && toBig(q[:]).Cmp(wq) != 0) {
			t.Fatalf("MulDiv(%v,%v,%v)", x, y, d)
		}
	}
}
