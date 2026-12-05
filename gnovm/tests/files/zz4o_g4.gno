// PKGPATH: gno.land/r/demo/zz4og4
// GNO: 0.10
package zz4og4

type Box struct{ V int }

type T struct{}

func (t *T) put(b mut *Box) { b.V++ }

type W interface{ put(b *Box) }

var saved = &Box{V: 1}

var t = &T{}

func main(cur realm) {
	var x any = t
	switch v := x.(type) {
	case W:
		v.put(saved)
	}
	println("box:", saved.V)
}

// Output:
// box: 1
