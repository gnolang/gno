// PKGPATH: gno.land/r/demo/v3inf6
// GNO: 0.10
package v3inf6

import "filetests/extern/v3iter"

var n int

var saved func() int

func main(cur realm) {
	// A read-only helper may still be captured by a stored func, or deferred.
	get := func() int { return n }
	saved = func() int { return get() }
	show := func() { println("show") }
	defer show()
	defer v3iter.Run(show)
	run := v3iter.Run
	run(show)
	println(saved())
	println("n:", n)
}

// Output:
// show
// 0
// n: 0
// show
// show
