// PKGPATH: gno.land/r/zrealm_lend_box_guardsetter
package zrealm_lend_box_guardsetter

import (
	"gno.land/r/tests/vm/lendboxattack"
	"gno.land/r/tests/vm/lendboxvictim"
)

func main(cur realm) {
	println("before:", lendboxvictim.Total())
	lendboxattack.GuardSetter(cross(cur))
	println("after:", lendboxvictim.Total())
}

// Output:
// before: 0

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): b.N
