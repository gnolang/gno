// PKGPATH: gno.land/r/demo/v3typeswitchifacemutrecvro
// GNO: 0.10
package v3typeswitchifacemutrecvro

type Box struct{ V int }

func (b mut *Box) add(d int) { b.V += d }

type adder interface{ mut add(int) }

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
// gno.land/r/demo/v3typeswitchifacemutrecvro/v3_typeswitch_iface_mut_recv_ro.gno:17:3-11: gno 0.10: cannot call mut method add on read-only gno.land/r/demo/v3typeswitchifacemutrecvro.adder (requires mut gno.land/r/demo/v3typeswitchifacemutrecvro.adder)
