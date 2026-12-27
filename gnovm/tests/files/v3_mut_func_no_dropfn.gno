// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func main(cur realm) { var mk func() func() int = counter; println(mk()()) }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_dropfn.gno:9:28-58: gno 0.10: incompatible mut/scoped qualifiers assigning func() mut func() int to func() func() int
