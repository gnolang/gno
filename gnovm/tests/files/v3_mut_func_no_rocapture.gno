// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func main(cur realm) {
	n := counter()
	f := func() int { return n() }
	g := []func() int{f}
	println(g[0]())
}

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_rocapture.gno:11:27-30: gno 0.10: cannot call n here: calling it changes its own state, and it is read-only here
