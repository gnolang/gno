// PKGPATH: gno.land/r/tests/vm/scratchmakeronly
package scratchmakeronly

import "gno.land/r/tests/vm/scratchvictim"

var G func()

// G runs read-only (called by value). The object NewObj returns belongs to
// scratchvictim; only scratchvictim's code may write it, not this stretch.
func main(cur realm) {
	G = func() {
		o := scratchvictim.NewObj()
		o.Val = 666
		scratchvictim.SaveObj(cross(cur), o)
	}
	G()
	G = nil
	println(scratchvictim.Get())
}

// Error:
// gno.land/r/tests/vm/scratchmakeronly's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): o<VPBlock(1,0)>.Val
