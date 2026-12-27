// PKGPATH: gno.land/r/tests/vm/wrapimported
package wrapimported

import (
	"gno.land/p/demo/tests/wraplib"
	v "gno.land/r/tests/vm/wrapvictim"
)

// A library closure writes the acting realm's fresh objects in a read-only
// stretch when that realm imports the closure's package directly, whoever
// made the closure and however it is wrapped.
func main(cur realm) {
	mine := wraplib.Maker()
	theirs := v.Give(cross(cur))
	for _, f := range []func([]int){mine, theirs} {
		var n int
		println("direct", revive(func() { n = v.Direct(cross(cur), f) }), n)
		println("slice", revive(func() { n = v.Slice(cross(cur), []func([]int){f}) }), n)
		println("map", revive(func() { n = v.Map(cross(cur), map[int]func([]int){0: f}) }), n)
		println("ptr", revive(func() { n = v.Ptr(cross(cur), &f) }), n)
		println("captured", revive(func() { n = v.Captured(cross(cur), func() func([]int) { return f }) }), n)
	}
	s, mp, p := v.GiveAll(cross(cur), false)
	println("their slice", v.Slice(cross(cur), s))
	println("their map", v.Map(cross(cur), mp))
	println("their ptr", v.Ptr(cross(cur), p))
	println("local", v.Local(cross(cur)))
}

// Output:
// direct undefined 44
// slice undefined 44
// map undefined 44
// ptr undefined 44
// captured undefined 44
// direct undefined 44
// slice undefined 44
// map undefined 44
// ptr undefined 44
// captured undefined 44
// their slice 44
// their map 44
// their ptr 44
// local 44
