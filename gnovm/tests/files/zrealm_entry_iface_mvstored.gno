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
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): x.Field
