// PKGPATH: gno.land/r/demo/v3ifacemutrecvro
// GNO: 0.10
package v3ifacemutrecvro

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
// method add was called through plain interface gno.land/r/demo/v3ifacemutrecvro.adder, so it runs read-only (take it as mut gno.land/r/demo/v3ifacemutrecvro.adder): b<VPBlock(1,0)>.V
