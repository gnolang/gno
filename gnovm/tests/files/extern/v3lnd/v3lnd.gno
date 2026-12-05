package v3lnd

import "gno.land/p/nt/avl/v0"

type Box struct{ V int }

func Launder(b *Box) {
	t := avl.NewTree()
	t.Set("k", b)
	v, _ := t.GetMut("k")
	p := v.(mut *Box)
	p.V = 778
}

// LaunderSwitch is Launder written as a type switch.
func LaunderSwitch(b *Box) {
	t := avl.NewTree()
	t.Set("k", b)
	v, _ := t.GetMut("k")
	switch p := v.(type) {
	case mut *Box:
		p.V = 778
	default:
		println("no mut match")
	}
}
