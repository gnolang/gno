// PKGPATH: gno.land/r/test/curcallindexexternal
package curcallindexexternal

// A cur-call through an index is not evaluated at preprocess; the runtime
// check rejects it (machine.go, hence no file:line prefix).

import "gno.land/r/tests/vm/staticeval"

func main(cur realm) {
	[]func(cur realm){staticeval.Touch}[0](cur)
}

// Error:
// cannot cur-call to external realm function gno.land/r/tests/vm/staticeval.Touch from gno.land/r/test/curcallindexexternal
