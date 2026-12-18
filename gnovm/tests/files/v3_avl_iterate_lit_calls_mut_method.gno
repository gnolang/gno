// PKGPATH: gno.land/r/demo/v3avliteratelitcallsmutmethod
// GNO: 0.10
package v3avliteratelitcallsmutmethod

import "gno.land/p/nt/avl/v0"

type Acc struct{ N int }

func (a mut *Acc) visit(k string, v any) bool { a.N++; return false }

var acc = &Acc{}
var tree = avl.NewTree()

func init() { tree.Set("a", 1); tree.Set("b", 2) }

func main(cur realm) {
	tree.Iterate("", "", func(k string, v any) bool { return acc.visit(k, v) })
	println("N:", acc.N)
}

// Output:
// N: 2
