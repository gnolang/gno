// PKGPATH: gno.land/r/lendlintlibkept
package lendlintlibkept

import "gno.land/p/nt/avl/v0"

var (
	tree   avl.Tree
	stored func()
)

// A kept literal calling a library mutator on the realm's state runs read-only.
func main(cur realm) {
	stored = func() { tree.Set("a", 1) }
	stored()
}

// Error:
// gno.land/r/lendlintlibkept's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): tree<VPBlock(1,0)>.node
