// PKGPATH: gno.land/r/tests/vm/scratchmakeronlyctl
package scratchmakeronlyctl

import "gno.land/r/tests/vm/scratchvictim"

// Writable code may not write another realm's fresh object either.
func main(cur realm) {
	o := scratchvictim.NewObj()
	o.Val = 666
	scratchvictim.SaveObj(cross(cur), o)
	println(scratchvictim.Get())
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): o<VPBlock(1,1)>.Val
