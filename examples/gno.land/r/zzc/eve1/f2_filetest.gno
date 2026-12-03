// PKGPATH: gno.land/r/zzc/eve1
package eve1

import "gno.land/r/zzc/rv1"

func main(cur realm) {
	rv1.Apply(cross(cur), rv1.Peek().Set)
	println("V:", rv1.V())
}

// Error:
// gno.land/r/zzc/rv1's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): b<VPBlock(1,0)>.V
