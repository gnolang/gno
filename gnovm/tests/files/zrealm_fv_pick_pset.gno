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
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): tree.node
