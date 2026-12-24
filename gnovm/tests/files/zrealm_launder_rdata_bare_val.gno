// PKGPATH: gno.land/r/launderrh_bv
package launderrh_bv

// /r/-declared container with VALUE FIELD of methods-less /p/-type.
// Attacker tries direct field write into the inner value's field.

import (
	"gno.land/r/tests/vm/launderrvictim"
)

func main(cur realm) {
	println("before:", launderrvictim.ReadBareVal())

	w := launderrvictim.GetWithBareVal()
	w.Inner.Field = "pwnd-direct-val"

	println("after: ", launderrvictim.ReadBareVal())
}

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): w.Inner.Field
