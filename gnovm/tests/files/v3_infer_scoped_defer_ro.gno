// PKGPATH: gno.land/r/demo/v3infj
// GNO: 0.10
package v3infj

import "filetests/extern/v3iter"

var n int

// Deferring gives nothing the function does not have.
func peek() {
	add := func() { n++ }
	defer add()
}

var _ = v3iter.Run

func main(cur realm) {
	peek()
	println("n:", n)
}

// Error:
// gno.land/r/demo/v3infj/v3_infer_scoped_defer_ro.gno:11:18-19: gno 0.10: cannot mutate realm global n in a read-only function (add cur realm parameter or pass mut data)
