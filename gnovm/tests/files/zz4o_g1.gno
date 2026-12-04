// PKGPATH: gno.land/r/demo/zz4og1
// GNO: 0.10
package zz4og1

type Box struct{ V int }

func (b mut *Box) add(d int) { b.V += d }

type adder interface{ add(int) }

var saved = &Box{V: 1}

func main(cur realm) {
	var ai adder = saved
	ai.add(5)
	println("box:", saved.V)
}

// Error:
// gno.land/r/demo/zz4og1/zz4o_g1.gno:14:6-22: interrealm v3: cannot satisfy non-mut interface gno.land/r/demo/zz4og1.adder with *gno.land/r/demo/zz4og1.Box because method add requires a mut receiver or takes a mut/scoped parameter (use mut gno.land/r/demo/zz4og1.adder)
