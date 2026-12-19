// PKGPATH: gno.land/r/test/curcallpkgvarexternal
package curcallpkgvarexternal

// A cur-call through another package's variable is not evaluated at
// preprocess; the runtime check rejects it (machine.go, hence no file:line
// prefix).

import "gno.land/r/tests/vm/staticeval"

func main(cur realm) {
	staticeval.TouchVar(cur)
}

// Error:
// cannot cur-call to external realm function gno.land/r/tests/vm/staticeval.Touch from gno.land/r/test/curcallpkgvarexternal
