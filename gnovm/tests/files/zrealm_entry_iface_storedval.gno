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
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): x<VPBlock(1,1)>.Field
