// PKGPATH: gno.land/r/deferrevivelit
package deferrevivelit

var Count int

// A deferred revive runs its literal in place, as revive does.
func Bump(cur realm) int {
	defer revive(func() { Count++ })
	return Count
}

func main(cur realm) {
	Bump(cross(cur))
	Bump(cross(cur))
	println(Count)
}

// Output:
// 2
