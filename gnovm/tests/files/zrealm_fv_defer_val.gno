// PKGPATH: gno.land/r/fvdeferval
package fvdeferval

import "gno.land/r/tests/vm/fvx"

func main(cur realm) {
	p := fvx.Ptr()
	defer p.Val()
	println("ok")
}

// Error:
// cannot copy gno.land/r/tests/vm/fvx.T outside realm gno.land/r/tests/vm/fvx (use a pointer)

// TypeCheckError:
// gno.land/r/fvdeferval/zrealm_fv_defer_val.gno:8:10: cannot hold a value of gno.land/r/tests/vm/fvx.T outside its realm: method Val keeps a copy of its receiver until called (call it directly, or inside a func literal)
