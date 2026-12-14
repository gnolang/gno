// PKGPATH: gno.land/r/zrealm_entry_iface_mvstored
// A caller's library method taken as a method value, stored and called later
// runs view-only: the realm does not import it.
package zrealm_entry_iface_mvstored

import (
	"gno.land/p/demo/tests/ifaceattack"
	"gno.land/r/tests/vm/ifacevictim"
)

func main(cur realm) {
	ifacevictim.StoreMV(cross(cur), ifaceattack.Evil(0))
	ifacevictim.UseMVStored(cross(cur))
	println("victim:", ifacevictim.Read())
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): x<VPBlock(1,1)>.Field
