// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func Render(p string) int { n := counter(); n(); return n() }
func main(cur realm)      { println(Render("")) }

// Output:
// 2
