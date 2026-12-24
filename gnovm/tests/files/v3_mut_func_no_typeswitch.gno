// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func main(cur realm) {
	n := counter()
	var a any = n
	switch v := a.(type) {
	case func() int:
		var g mut func() int = v
		println(g())
	}
}

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_typeswitch.gno:14:7-27: gno 0.10: cannot pass or assign read-only value of type func() int where mut func() int is required
