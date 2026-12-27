// PKGPATH: gno.land/r/zrealm_entry_pfunc_echo
package zrealm_entry_pfunc_echo

// A /p/ function value the victim hands back is still a value: ApplyOne
// calls it through a variable, so it runs read-only.

import (
	"gno.land/p/demo/tests/launderattack/v0"
	"gno.land/r/tests/vm/pfuncvictim"
)

func main(cur realm) {
	f := pfuncvictim.EchoSlice([]pfuncvictim.Fn{launderattack.EvilWrite})
	pfuncvictim.ApplyOne(cross(cur), f)
	println("victim:", pfuncvictim.Read())
}

// Error:
// gno.land/r/tests/vm/pfuncvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): i.Field
