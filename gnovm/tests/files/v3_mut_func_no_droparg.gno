// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func use(f func() int) int { return f() }
func main(cur realm)       { println(use(counter())) }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_droparg.gno:10:38-52: gno 0.10: cannot use mut func() int as func() int: calling it changes its own state, so its type must say mut func
