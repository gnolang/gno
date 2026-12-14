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
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): *(p<VPBlock(1,0)>)
