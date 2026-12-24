// PKGPATH: gno.land/r/demo/copyiface
// GNO: 0.10
package copyiface

import "gno.land/r/tests/vm/fvx"

var kf func() int

// An interface holding a T by value is known only at run time.
func main(cur realm) {
	i := fvx.Boxes[0].(fvx.I)
	kf = i.Val
	println(kf())
}

// Error:
// cannot copy gno.land/r/tests/vm/fvx.T outside realm gno.land/r/tests/vm/fvx (use a pointer)
