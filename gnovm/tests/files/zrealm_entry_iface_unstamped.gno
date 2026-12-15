// PKGPATH: gno.land/r/zrealm_entry_iface_unstamped
// A method value of the victim's own avl tree, built by a caller's library while
// view-only, has no stamp; the victim imports avl, yet the call acts for no realm.
package zrealm_entry_iface_unstamped

import (
	"gno.land/p/demo/tests/ifaceattack"
	"gno.land/r/tests/vm/ifacevictim"
)

func main(cur realm) {
	mk := ifaceattack.MakeSet
	ifacevictim.ApplySet(cross(cur), mk(ifacevictim.Tree()))
	println("victim has k:", ifacevictim.TreeHas())
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): tree<VPBlock(1,0)>.node
