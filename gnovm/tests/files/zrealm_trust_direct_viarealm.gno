// PKGPATH: gno.land/r/zrealm_trust_direct_viarealm
// t72b is imported only by another realm, t72q: its method runs read-only.
package zrealm_trust_direct_viarealm

import "gno.land/r/tests/vm/t72q"

var buf = []byte("....")

func Put(cur realm) {
	p := t72q.NewB()
	p.Put(buf)
}

func main(cur realm) {
	Put(cross(cur))
	println("buf:", string(buf))
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): b<VPBlock(1,1)>[(const (0 int))]
