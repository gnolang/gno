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
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): x.Field
