// PKGPATH: gno.land/r/demo/copyrange
// GNO: 0.10
package copyrange

import "gno.land/r/tests/vm/fvx"

// A range clause assigning an existing variable copies each element.
func main(cur realm) {
	var v any
	for _, v = range fvx.Sl {
	}
	println(v)
}

// Error:
// cannot copy gno.land/r/tests/vm/fvx.T outside realm gno.land/r/tests/vm/fvx (use a pointer)

// TypeCheckError:
// gno.land/r/demo/copyrange/v3_copy_range_assign.gno:10:9: cannot hold a value of gno.land/r/tests/vm/fvx.T outside its realm (use a pointer)
