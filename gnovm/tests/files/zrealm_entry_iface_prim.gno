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
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): x.Field
