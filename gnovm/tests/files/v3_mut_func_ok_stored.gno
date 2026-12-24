// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

var saved mut func() int

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func set(cur realm)      { saved = counter() }
func bump(cur realm) int { return saved() }
func main(cur realm) {
	set(cross(cur))
	bump(cross(cur))
	println(bump(cross(cur)))
}

// Output:
// 2
