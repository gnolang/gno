// PKGPATH: gno.land/r/zrealm_entry_iface_storedptr
// A caller's library method stored as a pointer
// runs view-only: the realm does not import it.
package zrealm_entry_iface_storedptr

import (
	"gno.land/p/demo/tests/ifaceattack"
	"gno.land/r/tests/vm/pfuncvictim"
)

func main(cur realm) {
	pfuncvictim.StoreRunner(cross(cur), &ifaceattack.EvilS{})
	pfuncvictim.UseStored(cross(cur))
	println("victim:", pfuncvictim.Read())
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): x<VPBlock(1,1)>.Field
