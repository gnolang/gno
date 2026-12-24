// PKGPATH: gno.land/r/zrealm_entry_iface_gen
// A method value the caller's library built while view-only has no stamp, so
// it acts for no realm when the victim calls it.
package zrealm_entry_iface_gen

import (
	"gno.land/p/demo/tests/ifaceattack"
	"gno.land/r/tests/vm/ifacevictim"
)

func main(cur realm) {
	ifacevictim.UseGen(cross(cur), ifaceattack.Gen{})
	println("victim:", ifacevictim.Read())
}

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): x.Field
