// PKGPATH: gno.land/r/demo/v3infb
// GNO: 0.10
package v3infb

import "filetests/extern/v3iter"

var n int

var saved func()

var _ = v3iter.Run

func main(cur realm) {
	// The lent literal keeps a func that holds add: add is not inferred.
	add := func() { n++ }
	v3iter.Run(func() { saved = func() { add() } })
	println("n:", n)
}

// Error:
// gno.land/r/demo/v3infb/v3_infer_scoped_viaesc.gno:15:18-19: gno 0.10: cannot mutate realm global n here (this func literal is read-only: it, or a func that uses it, is stored, returned, assigned again or passed to a parameter that is not `scoped func`; to write from it, give it a cur realm parameter and call it with cross)
