// PKGPATH: gno.land/r/test/curcalldeferifaceexternal
package curcalldeferifaceexternal

// A deferred cur-call through a lazy interface bind is not evaluated at
// preprocess; the runtime check rejects it (machine.go, hence no file:line
// prefix).

import "gno.land/r/tests/vm/staticeval"

func main(cur realm) {
	defer staticeval.GetHitter().Hit(cur)
}

// Error:
// cannot cur-call to external realm function gno.land/r/tests/vm/staticeval.Hit from gno.land/r/test/curcalldeferifaceexternal
