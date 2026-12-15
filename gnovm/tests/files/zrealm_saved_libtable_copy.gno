// PKGPATH: gno.land/r/zrealm_saved_libtable_copy
package zrealm_saved_libtable_copy

// Library table called through a local copy: today it is already view-only.

import "gno.land/r/tests/vm/cbsaved"

func main(cur realm) {
	cbsaved.LibCopy(cross(cur))
	println("n:", cbsaved.LB.N)
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): b<VPBlock(1,0)>.N
