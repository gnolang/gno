// PKGPATH: gno.land/p/demo/v3unnamedembedok
// GNO: 0.10
package v3unnamedembedok

type Base struct{ V int }

func (b mut *Base) add(d int) { b.V += d }

type adder interface{ mut add(int) }

func main() {
	b := &Base{}
	var x mut any = &struct{ mut *Base }{b}
	x.(mut adder).add(1)
	println(b.V)
}

// Output:
// 1
