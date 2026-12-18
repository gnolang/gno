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
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): b<VPBlock(1,0)>.V
