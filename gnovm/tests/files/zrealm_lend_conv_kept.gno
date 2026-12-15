// PKGPATH: gno.land/r/lendconvkept
package lendconvkept

import "gno.land/p/nt/avl/v0"

var (
	keep  avl.IterCbFn
	total int
)

func hold(cb avl.IterCbFn) { keep = cb }

// A converted literal the callee stores is a plain stored function.
func main(cur realm) {
	hold(avl.IterCbFn(func(k string, v any) bool { total++; return false }))
	keep("", nil)
}

// Error:
// gno.land/r/lendconvkept's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): (const (ref(gno.land/r/lendconvkept) package{})).total
