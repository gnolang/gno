// PKGPATH: gno.land/r/demo/v3mutifaceassertnm
// GNO: 0.10
package v3mutifaceassertnm

type Base struct{ V int }

func (b mut *Base) add(d int) { b.V += d }

type adder interface{ mut add(int) }

type L struct{ *Base }

func main(cur realm) {
	var x mut any = &L{&Base{}}
	if _, ok := x.(mut adder); ok {
		panic("should not match")
	}
	x.(mut adder).add(1)
}

// Error:
// *gno.land/r/demo/v3mutifaceassertnm.L doesn't implement mut interface {mut add func(int)} (method add promoted mut receiver traverses a non-mut embedded pointer)
