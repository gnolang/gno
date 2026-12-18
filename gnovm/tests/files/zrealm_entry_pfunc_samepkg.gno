// PKGPATH: gno.land/r/zrealm_entry_pfunc_samepkg
package zrealm_entry_pfunc_samepkg

// The library's own exported writer, passed in by the attacker and called by
// the library through a value, is still a value: it runs read-only.

import (
	"gno.land/p/demo/tests/pfuncbind"
	"gno.land/r/tests/vm/pfuncvictim"
)

func main(cur realm) {
	pfuncvictim.Hof(cross(cur), pfuncbind.Clobber)
	println("victim:", pfuncvictim.Read())
}

// Error:
// gno.land/r/tests/vm/pfuncvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): x<VPBlock(1,0)>.Field
