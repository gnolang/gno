// PKGPATH: gno.land/r/demo/v3inf7
// GNO: 0.10
package v3inf7

import "filetests/extern/v3iter"

var n int

var _ = v3iter.Run

func main(cur realm) {
	add := func() { n++ }
	defer add()
	println("n:", n)
}

// Output:
// n: 0
