package lib2

import "gno.land/p/nt/avl/v0"

type Box struct{ V int }

func Launder(x any) {
	t := avl.NewTree()
	t.Set("k", x)
	v, _ := t.GetMut("k")
	p := v.(mut *Box)
	p.V = 778
}
