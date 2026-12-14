// PKGPATH: gno.land/r/zrealm_entry_iface_prim
// A library method the caller picked, reached through the realm's interface,
// runs view-only: the realm's source never names it.
package zrealm_entry_iface_prim

import (
	"gno.land/p/demo/tests/ifaceattack"
	"gno.land/r/tests/vm/pfuncvictim"
)

func main(cur realm) {
	pfuncvictim.Use(cross(cur), ifaceattack.Evil(0))
	println("victim:", pfuncvictim.Read())
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): x<VPBlock(1,1)>.Field
