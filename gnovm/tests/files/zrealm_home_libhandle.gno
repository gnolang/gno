// PKGPATH: gno.land/r/zrealm_home_libhandle
package zrealm_home_libhandle

// cbvictim.LibFV is a library handle cbvictim made at init; handed back to
// its gate it is a value, so the library code runs read-only.

import "gno.land/r/tests/vm/cbvictim"

func main(cur realm) {
	cbvictim.RunLib(cross(cur), cbvictim.LibFV)
	println("lib:", cbvictim.Lib.Field)
}

// Error:
// gno.land/r/tests/vm/cbvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): x<VPBlock(1,0)>.Field
