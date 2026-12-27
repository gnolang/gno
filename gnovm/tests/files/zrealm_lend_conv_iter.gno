// PKGPATH: gno.land/r/lendconviter
package lendconviter

import (
	"gno.land/p/nt/addrset/v0"
	"gno.land/p/nt/avl/rotree/v0"
	"gno.land/p/nt/avl/v0"
)

var (
	tree  avl.Tree
	set   addrset.Set
	total int
)

func init() {
	tree.Set("a", 1)
	tree.Set("b", 2)
	set.Add(address("g1wymu47drhr0kuq2098m792lytgtj2nyx77yrsm"))
}

// A lent literal keeps its loan when converted to a named func type, by the
// caller or inside the library (addrset wraps it for bptree).
func main(cur realm) {
	tree.Iterate("", "", func(k string, v any) bool { total++; return false })
	tree.Iterate("", "", avl.IterCbFn(func(k string, v any) bool { total++; return false }))
	set.IterateByOffset(0, 10, func(a address) bool { total++; return false })
	addrset.NewReadonlySet(&set).IterateByOffset(0, 10, func(a address) bool { total++; return false })
	rotree.Wrap(&tree, nil).Iterate("", "", func(k string, v any) bool { total++; return false })
	var ro rotree.IReadOnlyTree = rotree.Wrap(&tree, nil)
	ro.Iterate("", "", func(k string, v any) bool { total++; return false })
	println(total)
}

// Output:
// 10
