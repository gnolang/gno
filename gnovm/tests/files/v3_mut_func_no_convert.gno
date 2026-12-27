// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func main(cur realm) { var f func() int = (func() int)(counter()); println(f()) }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_convert.gno:9:28-66: gno 0.10: cannot use mut func() int as func() int: calling it changes its own state, so its type must say mut func
