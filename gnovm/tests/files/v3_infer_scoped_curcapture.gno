// PKGPATH: gno.land/r/demo/v3infc
// GNO: 0.10
package v3infc

import "filetests/extern/v3iter"

var n int

func bump(cur realm) { n++ }

func main(cur realm) {
	// A scoped helper may use cur, as any lent literal may.
	add := func() { bump(cur) }
	add()
	v3iter.Run(add)
	println("n:", n)
}

// Output:
// n: 2
