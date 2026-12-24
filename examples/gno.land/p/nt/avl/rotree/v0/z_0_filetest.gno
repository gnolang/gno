// PKGPATH: gno.land/r/test
// GNO: 0.10
package test

import (
	"gno.land/p/nt/avl/rotree/v0"
	"gno.land/p/nt/avl/v0"
)

// A gno 0.10 realm lends a callback to the read-only tree's iterators.
func main() {
	tree := avl.NewTree()
	tree.Set("a", 1)
	tree.Set("b", 2)
	ro := rotree.Wrap(tree, nil)
	n := 0
	ro.Iterate("", "", func(key string, value any) bool { n++; return false })
	ro.ReverseIterateByOffset(0, 1, func(key string, value any) bool { println(key); return false })
	println(n)
}

// Output:
// b
// 2
