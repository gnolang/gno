// PKGPATH: gno.land/r/demo/addrvar
// GNO: 0.10
package addrvar

import "gno.land/r/tests/vm/fvx"

// Taking the address of another package's variable is a read.
func main(cur realm) {
	p := &fvx.Boxes
	println(len(*p))
}

// Output:
// 1
