// PKGPATH: gno.land/r/zrealm_entry_iface_storedval
// A struct value the realm stored is its own object, but the realm does not
// import the method's package, so the call still runs view-only.
package zrealm_entry_iface_storedval

import (
	"gno.land/p/demo/tests/ifaceattack"
	"gno.land/r/tests/vm/pfuncvictim"
)

func main(cur realm) {
	pfuncvictim.StoreRunner(cross(cur), ifaceattack.EvilV{})
	pfuncvictim.UseStored(cross(cur))
	println("victim:", pfuncvictim.Read())
}

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): x.Field
