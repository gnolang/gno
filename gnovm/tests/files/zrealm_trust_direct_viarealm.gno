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
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): b[0]
