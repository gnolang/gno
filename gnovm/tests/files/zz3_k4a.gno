// PKGPATH: gno.land/r/demo/zz3k4a
// GNO: 0.10
package zz3k4a

type Box struct{ V int }

var box = &Box{V: 1}

func bump(b mut *Box) { b.V++ }

func main(cur realm) {
	defer func() { println("V:", box.V) }()
	defer bump(box)
}

// Output:
// V: 2
