// PKGPATH: gno.land/r/demo/v3infd
// GNO: 0.10
package v3infd

import "filetests/extern/v3iter"

var n int

var _ = v3iter.Run

func main(cur realm) {
	total := 0
	var add func(int) = func(i int) { total += i }
	add(2)
	v3iter.Run(func() { add(3) })
	n = total
	println("n:", n)
}

// Output:
// n: 5
