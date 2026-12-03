package rvb2

import (
	"gno.land/p/nt/avl/v0"
	"gno.land/p/zzc/lib2"
)

var (
	box  = &lib2.Box{V: 1}
	tree = avl.NewTree()
)

func init() {
	tree.Set("k", box)
}

func Touch()                   { lib2.Launder(box) }
func Each(cur realm, f func()) { f() }
func V() int                   { return box.V }

func UpdateOwn(cur realm, next int) {
	v, ok := tree.GetMut("k")
	if !ok {
		panic("missing key")
	}
	p := v.(mut *lib2.Box)
	p.V = next
}
