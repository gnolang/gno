// PKGPATH: gno.land/r/zrealm_entry_iface_map
// A caller's library method read from a map
// runs view-only: the realm does not import it.
package zrealm_entry_iface_map

import (
	"gno.land/p/demo/tests/ifaceattack"
	"gno.land/r/tests/vm/ifacevictim"
)

func main(cur realm) {
	ifacevictim.UseMap(cross(cur), map[string]ifacevictim.Runner{"a": ifaceattack.Evil(0)})
	println("victim:", ifacevictim.Read())
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): x<VPBlock(1,1)>.Field
