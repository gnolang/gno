// PKGPATH: gno.land/r/fvcopymv
package fvcopymv

import "gno.land/r/tests/vm/fvx"

var kf func() int

func main(cur realm) {
	kf = fvx.Ptr().Val
	println(kf())
}

// Error:
// cannot copy gno.land/r/tests/vm/fvx.T outside realm gno.land/r/tests/vm/fvx (use a pointer)

// TypeCheckError:
// gno.land/r/fvcopymv/zrealm_fv_copy_mv.gno:9:17: cannot hold a value of gno.land/r/tests/vm/fvx.T outside its realm: method Val keeps a copy of its receiver until called (call it directly, or inside a func literal)
