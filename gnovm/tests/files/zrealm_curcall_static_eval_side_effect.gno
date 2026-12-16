// PKGPATH: gno.land/r/test/curcallsideeffect
package curcallsideeffect

// Preprocessing must not run the callee's code: neverCalled never runs, so
// staticeval.Bump must not either.

import "gno.land/r/tests/vm/staticeval"

func target(cur realm) {}

func neverCalled(cur realm) {
	[]func(cur realm){target}[staticeval.Bump()](cur)
}

func main(cur realm) {
	println(staticeval.Bumps())
}

// Output:
// 0
