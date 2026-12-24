// PKGPATH: gno.land/r/zrealm_handle_lib_ro
package zrealm_handle_lib_ro

// A library function taken as a value in the victim's read-only code: the
// victim's gate runs it read-only and it writes nothing.

import "gno.land/r/tests/vm/cbvictim"

func main(cur realm) {
	cbvictim.RunLib(cross(cur), cbvictim.GetLib())
	println("lib:", cbvictim.Lib.Field)
}

// Error:
// gno.land/r/tests/vm/cbvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): x.Field
