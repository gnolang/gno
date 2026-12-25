// PKGPATH: gno.land/r/test/curcalldeferexternal
package curcalldeferexternal

// A deferred cur-call through a call is not evaluated at preprocess; the
// runtime check rejects it (machine.go, hence no file:line prefix).

import "gno.land/r/tests/vm/staticeval"

func main(cur realm) {
	defer staticeval.GetTouch()(cur)
}

// Error:
// cannot cur-call to external realm function gno.land/r/tests/vm/staticeval.Touch from gno.land/r/test/curcalldeferexternal
