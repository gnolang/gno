// PKGPATH: gno.land/r/test/curcallifaceexternal
package curcallifaceexternal

// A cur-call of an interface method on a call's result is not evaluated at
// preprocess; the runtime check rejects it (machine.go, hence no file:line
// prefix).

import "gno.land/r/tests/vm/staticeval"

func main(cur realm) {
	staticeval.GetHitter().Hit(cur)
}

// Error:
// cannot cur-call to external realm function gno.land/r/tests/vm/staticeval.Hit from gno.land/r/test/curcallifaceexternal
