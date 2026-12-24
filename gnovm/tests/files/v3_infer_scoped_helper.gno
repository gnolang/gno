// PKGPATH: gno.land/r/demo/v3inf1
// GNO: 0.10
package v3inf1

import "filetests/extern/v3iter"

var n int

// A local func that is only called may write, also from a lent callback.
var _ = v3iter.Run

func main(cur realm) {
	add := func(i int) { n += i }
	add(1)
	v3iter.Run(func() { add(10) })
	println("n:", n)
}

// Output:
// n: 11
