// PKGPATH: gno.land/r/tests/vm/borrowreadonlyviewlib
package borrowreadonlyviewlib

import (
	"gno.land/p/demo/tests/setlib"
	"gno.land/r/tests/vm/borrowview"
)

// A method of a library-owned value called from view-only code stays
// view-only: a heap item it writes is refused when it would be stored.
func main(cur realm) {
	borrowview.RunIface(cross(cur), setlib.ViaShared{})
	println("stored")
}

// Error:
// gno.land/r/tests/vm/borrowview: an object written by read-only code would be stored (do the write in a crossing function of gno.land/r/tests/vm/borrowview, called with cross)
