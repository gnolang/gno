// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func main(cur realm) { s := []mut func() int{counter()}; var q []func() int = s; println(q[0]()) }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_dropelem.gno:9:62-80: gno 0.10: incompatible mut/scoped qualifiers assigning mut []mut func() int to []func() int
