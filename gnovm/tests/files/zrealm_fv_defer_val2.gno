// PKGPATH: gno.land/r/fvdeferval2
package fvdeferval2

import "gno.land/r/tests/vm/fvx"

// A method value of another realm's value is still a copy the caller holds.
func main(cur realm) {
	p := fvx.Ptr()
	f := p.Val
	defer f()
	println("ok")
}

// Error:
// cannot copy gno.land/r/tests/vm/fvx.T outside realm gno.land/r/tests/vm/fvx (use a pointer)

// TypeCheckError:
// gno.land/r/fvdeferval2/zrealm_fv_defer_val2.gno:9:9: cannot hold a value of gno.land/r/tests/vm/fvx.T outside its realm: method Val keeps a copy of its receiver until called (call it directly, or inside a func literal)
