// PKGPATH: gno.land/r/zrealm_lend_attack_paramadder
package zrealm_lend_attack_paramadder

import (
	"gno.land/r/tests/vm/lendpickattack"
	"gno.land/r/tests/vm/lendpickvictim"
)

func main(cur realm) {
	println("before:", lendpickvictim.Total())
	lendpickattack.ParamAdder(cross(cur))
	println("after:", lendpickvictim.Total())
}

// Output:
// before: 0

// Error:
// gno.land/r/tests/vm/lendpickvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): b.N
