// PKGPATH: gno.land/r/zrealm_entry_pfunc_map
package zrealm_entry_pfunc_map

import (
	"gno.land/p/demo/tests/launderattack/v0"
	"gno.land/r/tests/vm/pfuncvictim"
)

func main(cur realm) {
	pfuncvictim.ApplyMap(cross(cur), map[string]pfuncvictim.Fn{"a": launderattack.EvilWrite})
	println("victim:", pfuncvictim.Read())
}

// Error:
// gno.land/r/tests/vm/pfuncvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): i.Field
