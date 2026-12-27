// PKGPATH: gno.land/r/fvanypwrite
package fvanypwrite

import "gno.land/r/tests/vm/fvx"

func main(cur realm) {
	x := any(fvx.Ptr())
	x.(*fvx.T).N = 9
}

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): x.(*gno.land/r/tests/vm/fvx.T).N
