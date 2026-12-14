// PKGPATH: gno.land/r/tests/vm/borrowreadonlyview
package borrowreadonlyview

import (
	"gno.land/p/demo/tests/setlib"
	"gno.land/r/tests/vm/borrowview"
)

// View-only library code writes a heap item: storing it is refused.
func main(cur realm) {
	borrowview.RunIface(cross(cur), setlib.Direct{})
	println("stored")
}

// Error:
// gno.land/r/tests/vm/borrowview: an object written by read-only code would be stored (do the write in a crossing function of gno.land/r/tests/vm/borrowview, called with cross)
