// PKGPATH: gno.land/r/demo/v3inf8
// GNO: 0.10
package v3inf8

import "filetests/extern/v3iter"

var n int

// The function itself is read-only, so its helper is too.
func peek() {
	add := func() { n++ }
	v3iter.Run(add)
}

func main(cur realm) {
	peek()
	println("n:", n)
}

// Error:
// gno.land/r/demo/v3inf8/v3_infer_scoped_noncross.gno:11:18-19: gno 0.10: cannot mutate realm global n in a read-only function (add cur realm parameter or pass mut data)
