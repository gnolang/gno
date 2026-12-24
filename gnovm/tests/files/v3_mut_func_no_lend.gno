// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func lend(f scoped func() int) int { return f() }
func main(cur realm)               { println(lend(counter())) }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_lend.gno:10:46-61: gno 0.10: cannot use mut func() int as scoped func() int: calling it changes its own state, so its type must say mut func
