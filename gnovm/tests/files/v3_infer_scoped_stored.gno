// PKGPATH: gno.land/r/demo/v3inf3
// GNO: 0.10
package v3inf3

import "filetests/extern/v3iter"

var n int

var saved func()

var _ = v3iter.Run

func main(cur realm) {
	// Stored, so it is not inferred: anyone holding it could run it later.
	add := func() { n++ }
	saved = add
	add()
	println("n:", n)
}

// Error:
// gno.land/r/demo/v3inf3/v3_infer_scoped_stored.gno:15:18-19: gno 0.10: cannot mutate realm global n here (this func literal is read-only: it, or a func that uses it, is stored, returned, assigned again or passed to a parameter that is not `scoped func`; to write from it, give it a cur realm parameter and call it with cross)
