// PKGPATH: gno.land/r/test/curcallmethodexternal
package curcallmethodexternal

// A cur-call of a method on a call's result is not evaluated at preprocess;
// the runtime check rejects it (machine.go, hence no file:line prefix).

import "gno.land/r/tests/vm/staticeval"

func main(cur realm) {
	staticeval.GetObj().Hit(cur)
}

// Error:
// cannot cur-call to external realm function gno.land/r/tests/vm/staticeval.Hit from gno.land/r/test/curcallmethodexternal
