// PKGPATH: gno.land/r/demo/zz3h5
// GNO: 0.10
package zz3h5

import "gno.land/p/nt/avl/v0"

type Acc struct{ N int }

func (a mut *Acc) visit(k string, v any) bool { a.N++; return false }

var tree = avl.NewTree()

func init() { tree.Set("a", 1); tree.Set("b", 2) }

func main(cur realm) {
	c := &Acc{}
	fn := c.visit
	tree.Iterate("", "", fn)
	println("N:", c.N)
}

// Output:
// N: 2
