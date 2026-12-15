// PKGPATH: gno.land/r/zrealm_entry_pfunc_viewonly_from
package zrealm_entry_pfunc_viewonly_from

// A view-only closure calls the victim's ApplyNC with EvilWrite; the victim's
// code, entered without crossing, runs read-only and writes nothing.

import (
	"gno.land/p/demo/tests/launderattack/v0"
	"gno.land/p/demo/tests/pfuncbind"
	"gno.land/r/tests/vm/pfuncvictim"
)

func main(cur realm) {
	cl := pfuncbind.Bind(pfuncvictim.ApplyNC, launderattack.EvilWrite)
	pfuncvictim.Call(cross(cur), cl)
	println("victim:", pfuncvictim.Read())
}

// Error:
// gno.land/r/tests/vm/pfuncvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): i<VPBlock(1,0)>.Field
