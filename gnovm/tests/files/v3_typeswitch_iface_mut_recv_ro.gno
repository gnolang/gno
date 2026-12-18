// PKGPATH: gno.land/r/demo/v3typeswitchifacemutrecvro
// GNO: 0.10
package v3typeswitchifacemutrecvro

type Box struct{ V int }

func (b mut *Box) add(d int) { b.V += d }

type adder interface{ add(int) }

var saved = &Box{V: 1}

func main(cur realm) {
	var x any = saved
	switch v := x.(type) {
	case adder:
		v.add(5)
	}
	println("box:", saved.V)
}

// Error:
// method add was called through plain interface gno.land/r/demo/v3typeswitchifacemutrecvro.adder, so it runs read-only (take it as mut gno.land/r/demo/v3typeswitchifacemutrecvro.adder): b<VPBlock(1,0)>.V
