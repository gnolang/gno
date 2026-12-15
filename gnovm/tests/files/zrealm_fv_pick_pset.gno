// PKGPATH: gno.land/r/zrealm_fv_pick_pset
// As pick_getter, the picked value being the /p/ avl Set method bound
// on the victim's stored tree. Must not write.

package zrealm_fv_pick_pset

import "gno.land/r/tests/vm/pickvault/victim"

type P struct{}

func (p *P) PickSet() func(string, any) bool { return victim.Tree().Set }

func main(cur realm) {
	victim.RunSet(cross(cur), &P{})
	println("size:", victim.Size())
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): tree<VPBlock(1,0)>.node
