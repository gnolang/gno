// PKGPATH: gno.land/r/demo/v3defermutargglobal
// GNO: 0.10
package v3defermutargglobal

type Box struct{ V int }

var box = &Box{V: 1}

func bump(b mut *Box) { b.V++ }

func main(cur realm) {
	defer func() { println("V:", box.V) }()
	defer bump(box)
}

// Output:
// V: 2
