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
// direct gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): v<VPBlock(1,0)>[(const (0 int))]
// slice gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): v<VPBlock(1,0)>[(const (0 int))]
// map gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): v<VPBlock(1,0)>[(const (0 int))]
// ptr gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): v<VPBlock(1,0)>[(const (0 int))]
// captured gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): v<VPBlock(1,0)>[(const (0 int))]
// direct gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): v<VPBlock(1,0)>[(const (0 int))]
// slice gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): v<VPBlock(1,0)>[(const (0 int))]
// map gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): v<VPBlock(1,0)>[(const (0 int))]
// ptr gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): v<VPBlock(1,0)>[(const (0 int))]
// captured gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): v<VPBlock(1,0)>[(const (0 int))]
// their slice gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): v<VPBlock(1,0)>[(const (0 int))]
// their map gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): v<VPBlock(1,0)>[(const (0 int))]
// their ptr gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): v<VPBlock(1,0)>[(const (0 int))]
// local gno.land/r/tests/vm/wrapvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): v<VPBlock(1,0)>[(const (0 int))]
// 0
