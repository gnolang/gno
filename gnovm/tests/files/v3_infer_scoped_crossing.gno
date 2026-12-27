// PKGPATH: gno.land/r/demo/v3infa
// GNO: 0.10
package v3infa

import "filetests/extern/v3iter"

var n int

var saved func(cur realm)

var _ = v3iter.Run

func main(cur realm) {
	// A crossing literal outlives this call, so it may not carry add away.
	add := func() { n++ }
	saved = func(cur realm) { add() }
	println("n:", n)
}

// Error:
// gno.land/r/demo/v3infa/v3_infer_scoped_crossing.gno:15:18-19: gno 0.10: cannot mutate realm global n here (this func literal is read-only: it, or a func that uses it, is stored, returned, assigned again or passed to a parameter that is not `scoped func`; to write from it, give it a cur realm parameter and call it with cross)
