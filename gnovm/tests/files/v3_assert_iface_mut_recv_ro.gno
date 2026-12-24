// PKGPATH: gno.land/r/demo/v3assertifacemutrecvro
// GNO: 0.10
package v3assertifacemutrecvro

type Box struct{ V int }

func (b mut *Box) add(d int) { b.V += d }

type adder interface{ mut add(int) }

var saved = &Box{V: 1}

func main(cur realm) {
	var x any = saved
	ai := x.(adder)
	ai.add(5)
	println("box:", saved.V)
}

// Error:
// gno.land/r/demo/v3assertifacemutrecvro/v3_assert_iface_mut_recv_ro.gno:16:2-11: gno 0.10: cannot call mut method add on read-only gno.land/r/demo/v3assertifacemutrecvro.adder (requires mut gno.land/r/demo/v3assertifacemutrecvro.adder)
