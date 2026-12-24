// PKGPATH: gno.land/r/launderrh_bp
package launderrh_bp

// /r/-declared container with POINTER FIELD to methods-less /p/-type.
// Attacker tries direct field write through the pointer field.

import (
	"gno.land/r/tests/vm/launderrvictim"
)

func main(cur realm) {
	println("before:", launderrvictim.ReadBarePtr())

	w := launderrvictim.GetWithBarePtr()
	w.Inner.Field = "pwnd-direct-ptr"

	println("after: ", launderrvictim.ReadBarePtr())
}

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): w.Inner.Field
