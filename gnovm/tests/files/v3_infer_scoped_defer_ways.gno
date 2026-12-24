// PKGPATH: gno.land/r/demo/v3infg
// GNO: 0.10
package v3infg

import "filetests/extern/v3iter"

var n int

// A local func may be deferred by name, used by a deferred literal, and run
// while a panic unwinds.
func work(cur realm) {
	inc := func() { n++ }
	twice := func() { inc(); inc() }
	defer inc()
	defer twice()
	defer func() { inc() }()
	v3iter.Run2(func() { defer inc() })
	var down func(int)
	down = func(i int) {
		if i > 0 {
			n += 100
			down(i - 1)
		}
	}
	defer down(2)
	defer func() { println("recovered:", recover()) }()
	panic("x")
}

func main(cur realm) {
	work(cur)
	println("n:", n)
}

// Output:
// recovered: x
// n: 206
