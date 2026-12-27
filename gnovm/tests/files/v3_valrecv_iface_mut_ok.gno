// PKGPATH: gno.land/p/demo/v3vi6
// GNO: 0.10
package v3vi6

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F += 1 }

type O struct{ S }
type I interface{ mut poke() }

// The value receiver writes through its mut field via mut I or a direct call.
func ok(o mut *O) {
	var i mut I = o
	i.poke()
	var a mut any = o
	a.(mut I).poke()
	o.poke()
}

func main() { var o mut *O = &O{S{p: &T{F: 1}}}; ok(o); o.S.poke(); println(o.p.F) }

// Output:
// 5
