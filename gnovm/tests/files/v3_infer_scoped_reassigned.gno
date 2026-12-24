// PKGPATH: gno.land/r/demo/v3inf9
// GNO: 0.10
package v3inf9

import "filetests/extern/v3iter"

var n int

var _ = v3iter.Run

func main(cur realm) {
	// Assigned twice: which literal runs is not known here.
	add := func() { n++ }
	if n == 0 {
		add = func() { n += 2 }
	}
	add()
	println("n:", n)
}

// Error:
// gno.land/r/demo/v3inf9/v3_infer_scoped_reassigned.gno:13:18-19: gno 0.10: cannot mutate realm global n here (this func literal is read-only: it, or a func that uses it, is stored, returned, assigned again or passed to a parameter that is not `scoped func`; to write from it, give it a cur realm parameter and call it with cross)
