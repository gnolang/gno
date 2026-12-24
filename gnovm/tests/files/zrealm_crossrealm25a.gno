// PKGPATH: gno.land/r/crossrealm
package crossrealm

import (
	"gno.land/r/tests/vm/crossrealm_b"
)

type Struct struct {
	A int
}

var ourS *Struct

func init(cur realm) {
	println("s = &Struct{A: 100}")
	s := &Struct{A: 100}
	println("crossrealm_b.SetObject(cross, &s.A)")
	crossrealm_b.SetObject(cross(cur), &s.A)
	println("ourS = s")
	ourS = s
}

func main(cur realm) {
	println("crossrealm_b.IncrementObject(cross)")
	println(crossrealm_b.IncrementObject(cross(cur)))
	println(ourS.A)
}

// Output:
// s = &Struct{A: 100}
// crossrealm_b.SetObject(cross, &s.A)
// ourS = s
// crossrealm_b.IncrementObject(cross)

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): *ptr
