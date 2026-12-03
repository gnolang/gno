package d2_v09_victim

import (
	"gno.land/p/nt/avl/v0"
	"gno.land/p/zzc/lib2"
)

var box = &lib2.Box{V: 1}

func WriteOwn(cur realm, v int) int {
	t := avl.NewTree()
	t.Set("k", box)
	lib2.SetInTree(t, "k", v)
	return box.V
}

func Touch() { lib2.Launder(box) }
func Each(cur realm, f func()) { f() }
func V() int { return box.V }
