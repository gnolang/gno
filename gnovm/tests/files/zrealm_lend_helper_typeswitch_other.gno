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
// gno.land/r/tests/vm/lendtsvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): count
