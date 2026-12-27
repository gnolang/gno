// PKGPATH: gno.land/r/demo/v3methexprown
// GNO: 0.10
package v3methexprown

type Box struct{ N int }

func (b mut *Box) set(v int) { b.N = v }

var g = &Box{N: 1}

// An own method expression called with its receiver is a call by name.
func main(cur realm) {
	(*Box).set(g, 99)
	println(g.N)
}

// Output:
// 99
