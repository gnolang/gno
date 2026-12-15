// PKGPATH: gno.land/r/zrealm_entry_iface_mvp
// A caller's library method taken as a method value (pointer receiver)
// runs view-only: the realm does not import it.
package zrealm_entry_iface_mvp

import (
	"gno.land/p/demo/tests/ifaceattack"
	"gno.land/r/tests/vm/ifacevictim"
)

func main(cur realm) {
	ifacevictim.UseMV(cross(cur), &ifaceattack.EvilS{})
	println("victim:", ifacevictim.Read())
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): x<VPBlock(1,1)>.Field
