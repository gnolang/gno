// PKGPATH: gno.land/r/demo/v3inf2
// GNO: 0.10
package v3inf2

import "filetests/extern/v3iter"

var n int

// Helpers calling helpers, one lent by name, and a recursive one.
var _ = v3iter.Run

func main(cur realm) {
	inc := func() { n++ }
	twice := func() { inc(); func() { inc() }() }
	twice()
	v3iter.Run2(twice)
	var down func(int)
	down = func(i int) {
		if i > 0 {
			inc()
			down(i - 1)
		}
	}
	v3iter.Run(func() { down(4) })
	println("n:", n)
}

// Output:
// n: 10
