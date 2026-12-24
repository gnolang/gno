// PKGPATH: gno.land/r/zrealm_trust_direct_deep
// The realm imports t72a, which imports t72b. A t72b method reached through
// the realm's own interface call is one hop too far: it runs read-only.
package zrealm_trust_direct_deep

import "gno.land/p/demo/tests/t72a"

var buf = []byte("....")

func Put(cur realm) {
	p := t72a.NewB()
	p.Put(buf)
}

func main(cur realm) {
	Put(cross(cur))
	println("buf:", string(buf))
}

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): b[0]
