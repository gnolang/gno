// PKGPATH: gno.land/r/zrealm_entry_pfunc_samepkg
package zrealm_entry_pfunc_samepkg

// The library's own exported writer, passed in by the attacker and called by
// the library through a value, is still a value: it runs view-only.

import (
	"gno.land/p/demo/tests/pfuncbind"
	"gno.land/r/tests/vm/pfuncvictim"
)

func main(cur realm) {
	pfuncvictim.Hof(cross(cur), pfuncbind.Clobber)
	println("victim:", pfuncvictim.Read())
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): x<VPBlock(1,0)>.Field
