// PKGPATH: gno.land/r/tests/vm/wrapuntrusted
package wrapuntrusted

import (
	"gno.land/p/demo/tests/farlib"
	v "gno.land/r/tests/vm/wrapvictim"
)

// A closure of a library the acting realm does not import directly acts for
// no realm there, whoever made it and however it is wrapped.
func main(cur realm) {
	mine := farlib.Maker()
	theirs := v.GiveFar(cross(cur))
	for _, f := range []func([]int){mine, theirs} {
		var n int
		println("direct", revive(func() { n = v.Direct(cross(cur), f) }), n)
		println("slice", revive(func() { n = v.Slice(cross(cur), []func([]int){f}) }), n)
		println("map", revive(func() { n = v.Map(cross(cur), map[int]func([]int){0: f}) }), n)
		println("ptr", revive(func() { n = v.Ptr(cross(cur), &f) }), n)
		println("captured", revive(func() { n = v.Captured(cross(cur), func() func([]int) { return f }) }), n)
	}
	s, mp, p := v.GiveAll(cross(cur), true)
	println("their slice", revive(func() { v.Slice(cross(cur), s) }))
	println("their map", revive(func() { v.Map(cross(cur), mp) }))
	println("their ptr", revive(func() { v.Ptr(cross(cur), p) }))
	println("local", revive(func() { v.LocalFar(cross(cur)) }))
}

// Output:
// direct cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v[0] 0
// slice cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v[0] 0
// map cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v[0] 0
// ptr cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v[0] 0
// captured cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v[0] 0
// direct cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v[0] 0
// slice cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v[0] 0
// map cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v[0] 0
// ptr cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v[0] 0
// captured cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v[0] 0
// their slice cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v[0]
// their map cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v[0]
// their ptr cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v[0]
// local cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v[0]
