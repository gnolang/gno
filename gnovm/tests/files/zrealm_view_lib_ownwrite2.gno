// PKGPATH: gno.land/r/viewlibownwrite2
package viewlibownwrite2

import (
	"gno.land/p/demo/tests/viewfill"
	"gno.land/p/demo/tests/viewfillfac"
)

var _ viewfill.W

var buf = []int{0}

// Importing the method's package directly trusts it: the write goes through.
func main(cur realm) {
	f := viewfillfac.New()
	f.Fill(buf)
	println("ok", buf[0])
}

// Output:
// ok 7
