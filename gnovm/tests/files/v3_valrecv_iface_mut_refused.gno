// PKGPATH: gno.land/p/demo/v3vi7
// GNO: 0.10
package v3vi7

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

type O struct{ S }
type I interface{ mut poke() }

// A value receiver with mut fields satisfies a plain interface, but a call
// through it runs read-only (D1, D3): the write is refused.
func main() {
	o := &O{S{p: &T{F: 1}}}
	var i I = o.S
	defer func() { println(recover(), o.p.F) }()
	i.poke()
}

// Error:
// gno.land/p/demo/v3vi7/v3_valrecv_iface_mut_refused.gno:19:2-10: gno 0.10: cannot call mut method poke on read-only gno.land/p/demo/v3vi7.I (requires mut gno.land/p/demo/v3vi7.I)
