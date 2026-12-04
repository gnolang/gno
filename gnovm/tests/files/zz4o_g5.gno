// PKGPATH: gno.land/r/demo/zz4og5
// GNO: 0.10
package zz4og5

type Box struct{ V int }

func (b mut *Box) add(d int) { b.V += d }

type adder interface{ add(int) }

var saved = &Box{V: 1}

func main(cur realm) {
	var x any = saved
	ai := x.(adder)
	ai.add(5)
	println("box:", saved.V)
}

// Error:
// *gno.land/r/demo/zz4og5.Box doesn't implement non-mut interface {add func(int)} (method add requires a mut receiver or takes a mut/scoped parameter)
