// PKGPATH: gno.land/r/launderrh_be
package launderrh_be

// /r/-declared container EMBEDS a methods-less /p/-type
// (launderpkg.Bare). Attacker tries DIRECT field write through
// embedded-field promotion. No method dispatch, no Apply callback,
// no /p/-helper invocation. Pure attacker code mutating a field.
//
// Hypothesis: readonly taint on the /r/-container propagates to
// the inner /p/-typed field; the write check fires.

import (
	"gno.land/r/tests/vm/launderrvictim"
)

func main(cur realm) {
	println("before:", launderrvictim.ReadBareEmbed())

	w := launderrvictim.GetWithBareEmbed()
	w.Field = "pwnd-direct-embed"

	println("after: ", launderrvictim.ReadBareEmbed())
}

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): w.Bare.Field
