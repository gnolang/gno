// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}

type A struct{ f mut func() int }
type B struct{ f func() int }

func main(cur realm) { b := B(A{counter()}); println(b.f()) }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_dropfield.gno:13:29-44: gno 0.10: incompatible mut/scoped qualifiers assigning gno.land/r/demo/mutfn.A to gno.land/r/demo/mutfn.B
