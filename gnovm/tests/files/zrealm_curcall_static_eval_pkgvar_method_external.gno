// PKGPATH: gno.land/r/test/curcallpkgvarmethodexternal
package curcallpkgvarmethodexternal

// A cur-call of a method on another package's variable is not evaluated at
// preprocess; the runtime check rejects it (machine.go, hence no file:line
// prefix).

import "gno.land/r/tests/vm/staticeval"

func main(cur realm) {
	staticeval.O.Hit(cur)
}

// Error:
// cannot cur-call to external realm function gno.land/r/tests/vm/staticeval.Hit from gno.land/r/test/curcallpkgvarmethodexternal
