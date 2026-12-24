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
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): x.Field
