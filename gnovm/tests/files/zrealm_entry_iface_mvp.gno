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
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): x.Field
