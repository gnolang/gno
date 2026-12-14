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
// cannot modify object owned by another realm from library code (call a crossing function of the owning realm): tree<VPBlock(1,0)>.node
