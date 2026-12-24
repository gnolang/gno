// PKGPATH: gno.land/r/zrealm_handle_lib_gate
package zrealm_handle_lib_gate

// A library function in a reassigned local in the victim's gate is a value, not
// a call by name: it runs read-only and cannot write the victim's object.

import "gno.land/r/tests/vm/cbvictim"

func main(cur realm) {
	cbvictim.LibGate(cross(cur))
	println("lib:", cbvictim.Lib.Field)
}

// Error:
// gno.land/r/tests/vm/cbvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): x.Field
