// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

type T struct{ next mut func() int }

func peek(t *T) int  { return t.next() }
func main(cur realm) { println(peek(&T{})) }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_rostruct.gno:7:31-39: gno 0.10: cannot call t.next here: calling it changes its own state, and it is read-only here
