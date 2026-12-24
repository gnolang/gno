// PKGPATH: gno.land/r/demo/v3mutifaceassert
// GNO: 0.10
package v3mutifaceassert

type Base struct{ V int }

func (b mut *Base) add(d int) { b.V += d }

type adder interface{ mut add(int) }

type L struct{ mut *Base }

var saved mut any

func main(cur realm) {
	// Direct mut receiver: the dynamic type *Base carries no mut mark.
	p := &Base{}
	var x mut any = p
	x.(mut adder).add(1)
	if a, ok := x.(mut adder); ok {
		a.add(1)
	}
	println(p.V)

	// Promoted through a mut embedded pointer, on a stored value.
	saved = &L{&Base{}}
	saved.(mut adder).add(5)
	if a, ok := saved.(mut adder); ok {
		a.add(5)
	}
	println(saved.(mut *L).V)
}

// Output:
// 2
// 10
