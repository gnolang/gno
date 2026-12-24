// PKGPATH: gno.land/r/zrealm_lend_varg
package zrealm_lend_varg

import (
	"gno.land/p/demo/tests/lendlib"
	"gno.land/p/demo/tests/lendlib/keep"
)

var count int

var _ = keep.Holder{}

func attack() {
	w := func() { count++ }
	lendlib.RunV(w, func() {}, func() {})
}

func attempt() (r any) {
	defer func() { r = recover() }()
	attack()
	return nil
}

func main(cur realm) {
	println("refused:", attempt())
	println("count:", count)
}

// Output:
// refused: gno.land/r/zrealm_lend_varg's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): count
// count: 0
