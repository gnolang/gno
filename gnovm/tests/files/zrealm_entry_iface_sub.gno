// PKGPATH: gno.land/r/zrealm_entry_iface_sub
// A caller's library method reached through an embedding interface
// runs view-only: the realm does not import it.
package zrealm_entry_iface_sub

import (
	"gno.land/p/demo/tests/ifaceattack"
	"gno.land/r/tests/vm/ifacevictim"
)

func main(cur realm) {
	ifacevictim.UseSub(cross(cur), ifaceattack.Evil(0))
	println("victim:", ifacevictim.Read())
}

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): x.Field
