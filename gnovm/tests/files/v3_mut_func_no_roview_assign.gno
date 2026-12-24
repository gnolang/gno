// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}

type T struct{ next mut func() int }

func peek(t *T) int {
	c := 0
	ro := t.next
	ro = func() int { c++; return c }
	var a any = ro
	return a.(func() int)() + c
}
func main(cur realm) { t := &T{next: counter()}; println(peek(t)) }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_roview_assign.gno:15:20-21: gno 0.10: cannot mutate read-only reference c (requires mut qualifier) (a func that is stored, returned, assigned again or passed to a parameter that is not `scoped func` cannot write a variable declared outside it; to change its own state, give it the type `mut func`)
