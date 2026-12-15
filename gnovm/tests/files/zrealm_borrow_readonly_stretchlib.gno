// PKGPATH: gno.land/r/tests/vm/borrowreadonlystretchlib
package borrowreadonlystretchlib

import (
	"gno.land/r/tests/vm/borrowstretch"
)

// A method of a library-owned value called from a read-only stretch stays
// read-only: a heap item it writes is refused when it would be stored.
func main(cur realm) {
	borrowstretch.RunStretch(cross(cur), false)
	println("stored")
}

// Error:
// gno.land/r/tests/vm/borrowstretch: an object written by read-only code would be stored (do the write in a crossing function of gno.land/r/tests/vm/borrowstretch, called with cross)
