// PKGPATH: gno.land/r/zrealm_handle_lib_ro
package zrealm_handle_lib_ro

// A library function taken as a value in the victim's read-only code has no
// maker: the victim's gate runs it view-only and it writes nothing.

import "gno.land/r/tests/vm/cbvictim"

func main(cur realm) {
	cbvictim.RunLib(cross(cur), cbvictim.GetLib())
	println("lib:", cbvictim.Lib.Field)
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): x<VPBlock(1,0)>.Field
