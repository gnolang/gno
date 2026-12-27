// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func main(cur realm) { n := counter(); n(); var a any = n; println(a.(func() int)()) }

// Error:
// mut func() int is not of type func() int
