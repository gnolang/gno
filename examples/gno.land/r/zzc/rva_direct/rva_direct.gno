package rva_direct

type Box struct{ V int }

var box = &Box{V: 1}

func Touch() int {
	tmp := &Box{V: box.V + 1}
	return tmp.V
}

func WriteCrossing(cur realm, v int) {
	box.V = v
}

func V() int { return box.V }
