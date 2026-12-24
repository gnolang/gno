// PKGPATH: gno.land/r/demo/v3drl
// GNO: 0.10
package v3drl

var count int

// A literal written in `defer revive(...)` runs in place, as a deferred
// literal call does: it writes its frame's captures and the realm it runs in
// (revive's frame passes the caller's package on as the checked caller).
func main(cur realm) {
	x := 0
	func() { defer revive(func() { x++ }) }()
	println(x)
	func() { defer revive(func() { count += 2 }) }()
	println(count)
}

// Output:
// 1
// 2
