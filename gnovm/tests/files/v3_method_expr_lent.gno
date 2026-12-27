// PKGPATH: gno.land/r/demo/v3methexprlent
// GNO: 0.10
package v3methexprlent

import "gno.land/p/nt/avl/v0"

var count int

// A /p/ method expression called by name may be lent a callback.
func main(cur realm) {
	t := avl.NewTree()
	t.Set("a", 1)
	(*avl.Tree).Iterate(t, "", "", func(k string, v any) bool { count += 7; return false })
	println(count)
}

// Output:
// 7
