// PKGPATH: gno.land/r/demo/v3avl9
package v3avl9

import "gno.land/p/nt/avl/v0"

type setter interface {
	Set(key string, value any) bool
}

var tree = avl.NewTree()

// gno 0.9 code asserts a gno 0.10 tree to a plain interface and writes its
// own tree through it, as before interrealm v3.
func main() {
	var x any = tree
	_, ok := x.(avl.ITree)
	println("assert2 ITree:", ok)
	switch x.(type) {
	case setter:
		println("switch: setter")
	default:
		println("switch: default")
	}
	s := x.(setter)
	s.Set("a", 1)
	println("size:", tree.Size())
}

// Output:
// assert2 ITree: true
// switch: setter
// size: 1
