// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func main(cur realm) {
	n := counter()
	n()
	var a any = n
	var q [1]mut func() int = [1]func() int{a.(func() int)}
	println(q[0]())
}

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_widen_array.gno:13:6-57: gno 0.10: incompatible mut/scoped qualifiers assigning [1]func() int to [1]mut func() int
