// PKGPATH: gno.land/r/test/curcalldefermethodexternal
package curcalldefermethodexternal

// A deferred cur-call through a bound method is not evaluated at preprocess;
// the runtime check rejects it (machine.go, hence no file:line prefix).

import "gno.land/r/tests/vm/staticeval"

func main(cur realm) {
	defer staticeval.GetObj().Hit(cur)
}

// Error:
// cannot cur-call to external realm function gno.land/r/tests/vm/staticeval.Hit from gno.land/r/test/curcalldefermethodexternal
