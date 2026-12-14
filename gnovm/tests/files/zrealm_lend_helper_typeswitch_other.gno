// PKGPATH: gno.land/r/zrealm_lend_helper_typeswitch_other
package zrealm_lend_helper_typeswitch_other

import "gno.land/r/tests/vm/lendtsvictim"

// A caller picks which of the victim's plain functions runs in the victim's
// type switch: the call must stay read-only.
func main(cur realm) {
	println("before:", lendtsvictim.Count())
	lendtsvictim.Run(cross(cur), lendtsvictim.Bump)
	println("after:", lendtsvictim.Count())
}

// Output:
// before: 0

// Error:
// gno.land/r/tests/vm/lendtsvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): count<~VPBlock(3,0)>
