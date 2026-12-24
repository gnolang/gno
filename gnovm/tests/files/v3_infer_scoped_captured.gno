// PKGPATH: gno.land/r/demo/v3inf4
// GNO: 0.10
package v3inf4

import "filetests/extern/v3iter"

var n int

var saved func()

var _ = v3iter.Run

func main(cur realm) {
	// Captured by a stored func, which would carry it away.
	add := func() { n++ }
	saved = func() { add() }
	println("n:", n)
}

// Error:
// gno.land/r/demo/v3inf4/v3_infer_scoped_captured.gno:15:18-19: gno 0.10: cannot mutate realm global n here (this func literal is read-only: it, or a func that uses it, is stored, returned, assigned again or passed to a parameter that is not `scoped func`; to write from it, give it a cur realm parameter and call it with cross)
