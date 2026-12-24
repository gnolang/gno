// PKGPATH: gno.land/r/demo/v3infl
// GNO: 0.10
package v3infl

import "filetests/extern/v3iter"

var n int

// A returned func outlives the call, so it may not keep a counter.
func counter() func() int {
	c := 0
	return func() int { c++; return c }
}

var _ = v3iter.Run

func main(cur realm) {
	next := counter()
	next()
	println("n:", n)
}

// Error:
// gno.land/r/demo/v3infl/v3_infer_scoped_generator.gno:12:22-23: gno 0.10: cannot mutate read-only reference c (requires mut qualifier) (a func that is stored, returned, assigned again or passed to a parameter that is not `scoped func` cannot write a variable declared outside it; to change its own state, give it the type `mut func`)
