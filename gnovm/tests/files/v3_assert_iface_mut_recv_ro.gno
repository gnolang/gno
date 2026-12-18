// PKGPATH: gno.land/r/demo/v3assertifacemutrecvro
// GNO: 0.10
package v3assertifacemutrecvro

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
// method add was called through plain interface gno.land/r/demo/v3assertifacemutrecvro.adder, so it runs read-only (take it as mut gno.land/r/demo/v3assertifacemutrecvro.adder): b<VPBlock(1,0)>.V
