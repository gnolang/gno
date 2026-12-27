// PKGPATH: gno.land/r/zrealm_entry_pfunc_sortown
package zrealm_entry_pfunc_sortown

// A realm calling a stdlib function through a reassigned local in its gate
// holds a value, not a call by name: sort.Ints runs read-only.

import "gno.land/r/tests/vm/pfuncvictim"

func main(cur realm) {
	pfuncvictim.SortOwn(cross(cur))
	println(pfuncvictim.Ints())
}

// Error:
// gno.land/r/tests/vm/pfuncvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): x[i]
