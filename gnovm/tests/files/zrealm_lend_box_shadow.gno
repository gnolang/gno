// PKGPATH: gno.land/r/zrealm_lend_box_shadow
package zrealm_lend_box_shadow

import (
	"gno.land/r/tests/vm/lendboxattack"
	"gno.land/r/tests/vm/lendboxvictim"
)

func main(cur realm) {
	println("before:", lendboxvictim.Total())
	lendboxattack.Hook(cross(cur))
	println("refused:", revive(func() { lendboxvictim.RunHook(cross(cur)) }))
	println("after:", lendboxvictim.Total())
}

// Output:
// before: 0
// refused: gno.land/r/tests/vm/lendboxvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v.N
// after: 0
