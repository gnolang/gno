// PKGPATH: gno.land/r/tests/vm/wrapstored
package wrapstored

import (
	"gno.land/p/demo/tests/wraplib"
	v "gno.land/r/tests/vm/wrapvictim"
)

// A library closure called by value never writes the realm's saved data,
// even from a package the realm imports, however it is wrapped.
func main(cur realm) {
	mine := wraplib.Maker()
	theirs := v.Give(cross(cur))
	for _, f := range []func([]int){mine, theirs} {
		println("direct", revive(func() { v.Store(cross(cur), f) }))
		println("slice", revive(func() { v.StoreSlice(cross(cur), []func([]int){f}) }))
		println("map", revive(func() { v.StoreMap(cross(cur), map[int]func([]int){0: f}) }))
		println("ptr", revive(func() { v.StorePtr(cross(cur), &f) }))
		println("captured", revive(func() { v.StoreCaptured(cross(cur), func() func([]int) { return f }) }))
	}
	s, mp, p := v.GiveAll(cross(cur), false)
	println("their slice", revive(func() { v.StoreSlice(cross(cur), s) }))
	println("their map", revive(func() { v.StoreMap(cross(cur), mp) }))
	println("their ptr", revive(func() { v.StorePtr(cross(cur), p) }))
	println("local", revive(func() { v.StoreLocal(cross(cur)) }))
	println(v.Get())
}

// Output:
// direct gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v[0]
// slice gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v[0]
// map gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v[0]
// ptr gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v[0]
// captured gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v[0]
// direct gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v[0]
// slice gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v[0]
// map gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v[0]
// ptr gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v[0]
// captured gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v[0]
// their slice gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v[0]
// their map gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v[0]
// their ptr gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v[0]
// local gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): v[0]
// 0
