// PKGPATH: gno.land/r/demo/v3inf5
// GNO: 0.10
package v3inf5

import "filetests/extern/v3iter"

var n int

var run = v3iter.Run

func main(cur realm) {
	run(func() { n++ })
	println("n:", n)
}

// Output:
// n: 1
