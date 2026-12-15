// PKGPATH: gno.land/r/zrealm_lend_box_keepstored
package zrealm_lend_box_keepstored

import (
	"gno.land/r/tests/vm/lendboxattack"
	"gno.land/r/tests/vm/lendboxvictim"
)

func main(cur realm) {
	println("before:", lendboxvictim.Total())
	lendboxattack.KeepStored(cross(cur))
	lendboxattack.KeepStored(cross(cur))
	println("after:", lendboxvictim.Total())
}

// Output:
// before: 0

// Error:
// gno.land/r/tests/vm/lendboxvictim: an object written by read-only code would be stored (do the write in a crossing function of gno.land/r/tests/vm/lendboxvictim, called with cross)
