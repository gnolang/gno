// PKGPATH: gno.land/r/tests/vm/scratchuntrustedclosure
package scratchuntrustedclosure

import (
	"gno.land/p/demo/tests/optlib"
	"gno.land/r/tests/vm/scratchvictim"
)

var G func()

// A closure made in this read-only stretch, from a library scratchvictim does
// not import, acts for no realm there: it cannot write scratchvictim's object.
func main(cur realm) {
	G = func() {
		o := scratchvictim.Apply(optlib.SetTo(666))
		scratchvictim.SaveObj(cross(cur), o)
	}
	G()
	G = nil
	println(scratchvictim.Get())
}

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): *p
