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
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): b<VPBlock(1,1)>[(const (0 int))]
