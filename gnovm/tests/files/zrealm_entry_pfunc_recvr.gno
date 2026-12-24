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
// gno.land/r/tests/vm/pfuncvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): i.Field
