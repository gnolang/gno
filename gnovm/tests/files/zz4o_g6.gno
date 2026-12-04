// PKGPATH: gno.land/r/demo/zz4og6
// GNO: 0.10
package zz4og6

type Box struct{ V int }

func (b mut *Box) add(d int) { b.V += d }

type adder interface{ add(int) }

var saved = &Box{V: 1}

func main(cur realm) {
	var x any = saved
	ai, ok := x.(adder)
	println("ok:", ok, ai == nil)
}

// Output:
// ok: false true
