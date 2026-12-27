// PKGPATH: gno.land/r/tests/vm/borrowreadonlystretch
package borrowreadonlystretch

import (
	"gno.land/r/tests/vm/borrowstretch"
)

// A read-only stretch writes a heap item it did not make: storing it is refused.
func main(cur realm) {
	borrowstretch.RunStretch(cross(cur), true)
	println("stored")
}

// Error:
// gno.land/r/tests/vm/borrowstretch: an object written by read-only code would be stored (do the write in a crossing function of gno.land/r/tests/vm/borrowstretch, called with cross)
