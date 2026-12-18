// PKGPATH: gno.land/r/zrealm_entry_pfunc_pkgvar
package zrealm_entry_pfunc_pkgvar

// A package var holding a /p/ function is a value, not a name in source; the
// victim's gate copies it without a maker; the library code's write is refused.

import (
	"gno.land/p/demo/tests/launderattack/v0"
	"gno.land/r/tests/vm/pfuncvictim"
)

func main(cur realm) {
	pfuncvictim.SetHook(cross(cur), launderattack.EvilWrite)
	pfuncvictim.RunHook(cross(cur))
	println("victim:", pfuncvictim.Read())
}

// Error:
// gno.land/r/tests/vm/pfuncvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): i<VPBlock(1,0)>.Field
