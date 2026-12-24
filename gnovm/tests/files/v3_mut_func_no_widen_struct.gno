// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}

type P struct{ f func() int }
type M struct{ f mut func() int }

func main(cur realm) {
	n := counter()
	n()
	var a any = n
	m := M(P{a.(func() int)})
	println(m.f())
}

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_widen_struct.gno:17:7-27: gno 0.10: incompatible mut/scoped qualifiers assigning gno.land/r/demo/mutfn.P to gno.land/r/demo/mutfn.M
