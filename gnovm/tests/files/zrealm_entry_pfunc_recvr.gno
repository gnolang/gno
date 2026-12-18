// PKGPATH: gno.land/r/zrealm_entry_pfunc_recvr
// A function-typed receiver is a value, not a named function: calling it from
// the method runs read-only.
package zrealm_entry_pfunc_recvr

import (
	"gno.land/p/demo/tests/launderattack/v0"
	"gno.land/r/tests/vm/pfuncvictim"
)

func main(cur realm) {
	pfuncvictim.RunVHook(cross(cur), launderattack.EvilWrite)
	println("victim:", pfuncvictim.Read())
}

// Error:
// gno.land/r/tests/vm/pfuncvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): i<VPBlock(1,0)>.Field
