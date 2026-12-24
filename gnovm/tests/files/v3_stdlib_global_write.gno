// PKGPATH: gno.land/r/demo/v3stdgw
// GNO: 0.10
package v3stdgw

import "filetests/extern/v3stdgw"

// A non-crossing realm function runs read-only; the stdlib still writes its own state.
func peek() int { return v3stdgw.Next() }

func main(cur realm) {
	println(v3stdgw.Next(), peek())
	println(v3stdgw.Bump(), v3stdgw.Bump())
	v3stdgw.Seed(10)
	println(v3stdgw.Next(), v3stdgw.Next())
	println(v3stdgw.Hist())
}

// Output:
// 1 2
// 1 2
// 11 12
// slice[(1 int),(2 int)]
