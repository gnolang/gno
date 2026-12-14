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
