// PKGPATH: gno.land/r/launderrh_conv_iface_explicit
package launderrh_conv_iface_explicit

// CONVERSION VECTOR 2b: EXPLICIT cast to interface{}. Boxing holds no
// value, so the cast is accepted like the implicit assignment; the
// readonly mark travels with the pointer and the write is refused.

import (
	"gno.land/p/demo/tests/launderpkg/v0"
	"gno.land/r/tests/vm/launderrvictim"
)

func main(cur realm) {
	w := launderrvictim.GetWithBarePtr()
	box := interface{}(w.Inner)
	box.(*launderpkg.Bare).Field = "pwnd-explicit-iface"
}

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): box.(*gno.land/p/demo/tests/launderpkg/v0.Bare).Field
