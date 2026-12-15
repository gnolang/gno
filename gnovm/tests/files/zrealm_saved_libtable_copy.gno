// PKGPATH: gno.land/r/zrealm_saved_libtable_copy
package zrealm_saved_libtable_copy

// Library table called through a local copy: a value, so it runs read-only.

import "gno.land/r/tests/vm/cbsaved"

func main(cur realm) {
	cbsaved.LibCopy(cross(cur))
	println("n:", cbsaved.LB.N)
}

// Error:
// gno.land/r/tests/vm/cbsaved's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): b<VPBlock(1,0)>.N
