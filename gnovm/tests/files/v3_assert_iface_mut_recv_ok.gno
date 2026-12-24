// PKGPATH: gno.land/r/demo/v3assertifacemutrecvok
// GNO: 0.10
package v3assertifacemutrecvok

type Box struct{ V int }

func (b mut *Box) add(d int) { b.V += d }

type adder interface{ mut add(int) }

var saved = &Box{V: 1}

func main(cur realm) {
	var x any = saved
	ai, ok := x.(adder)
	println("ok:", ok, ai == nil)
}

// Output:
// ok: true false
