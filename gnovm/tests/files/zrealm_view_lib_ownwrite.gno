// PKGPATH: gno.land/r/viewlibownwrite
package viewlibownwrite

import "gno.land/p/demo/tests/viewfillfac"

var buf = []int{0}

// A /p/ method reached through an interface of a package this realm does not
// import runs view-only: its write to the realm's own slice is refused as such.
func main(cur realm) {
	f := viewfillfac.New()
	f.Fill(buf)
	println("ok", buf[0])
}

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): b[0]
