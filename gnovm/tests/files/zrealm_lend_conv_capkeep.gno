// PKGPATH: gno.land/r/lendconvcapkeep
package lendconvcapkeep

import "gno.land/p/nt/avl/v0"

var (
	tree  avl.Tree
	kept  func()
	count int
)

func init() { tree.Set("a", 1) }

// A parameter captured by a converted literal and kept there is not lent.
func each(f func()) {
	tree.Iterate("", "", avl.IterCbFn(func(k string, v any) bool { kept = f; return false }))
	kept()
}

func main(cur realm) {
	each(func() { count++ })
}

// Error:
// gno.land/r/lendconvcapkeep's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): count
