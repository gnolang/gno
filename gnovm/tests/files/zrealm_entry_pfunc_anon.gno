// PKGPATH: gno.land/r/zrealm_entry_pfunc_anon
package zrealm_entry_pfunc_anon

import (
	"gno.land/p/demo/tests/launderattack/v0"
	"gno.land/r/tests/vm/pfuncvictim"
)

func main(cur realm) {
	pfuncvictim.ApplyAnon(cross(cur), struct{ F pfuncvictim.Fn }{F: launderattack.EvilWrite})
	println("victim:", pfuncvictim.Read())
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): i<VPBlock(1,0)>.Field
