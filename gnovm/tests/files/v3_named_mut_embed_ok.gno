// PKGPATH: gno.land/p/demo/v3namedembed
// GNO: 0.10
package v3namedembed

type Base struct{ V int }

func (b mut *Base) add(d int) { b.V += d }

type adder interface{ mut add(int) }

type W struct{ mut *Base }

func main() {
	var x mut any = &W{&Base{}}
	x.(mut adder).add(1)
	// Unnamed types with mut that embed nothing keep working.
	var y mut any = &struct{ p mut *Base }{&Base{}}
	y.(mut *struct{ p mut *Base }).p.add(2)
	var z mut any = []mut *Base{&Base{}}
	z.(mut []mut *Base)[0].add(3)
	// A plain interface cannot reach the promoted mut method, so it may hold one.
	var w any = &struct{ mut *Base }{&Base{}}
	_ = w
	println(x.(*W).V, y.(*struct{ p mut *Base }).p.V, z.([]mut *Base)[0].V)
}

// Output:
// 1 2 3
