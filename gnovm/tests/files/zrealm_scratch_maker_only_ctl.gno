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
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): o.Val
