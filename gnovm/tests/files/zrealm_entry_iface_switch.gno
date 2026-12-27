// PKGPATH: gno.land/r/zrealm_entry_iface_switch
// A caller's library method reached by a type switch
// runs view-only: the realm does not import it.
package zrealm_entry_iface_switch

import (
	"gno.land/p/demo/tests/ifaceattack"
	"gno.land/r/tests/vm/ifacevictim"
)

func main(cur realm) {
	ifacevictim.UseSwitch(cross(cur), ifaceattack.Evil(0))
	println("victim:", ifacevictim.Read())
}

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): x.Field
