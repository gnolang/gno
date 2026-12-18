// PKGPATH: gno.land/p/demo/v3vi7
// GNO: 0.10
package v3vi7

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

type O struct{ S }
type I interface{ poke() }

// A value receiver with mut fields satisfies a plain interface, but a call
// through it runs read-only (D1, D3): the write is refused.
func main() {
	o := &O{S{p: &T{F: 1}}}
	var i I = o.S
	defer func() { println(recover(), o.p.F) }()
	i.poke()
}

// Output:
// method poke was called through plain interface gno.land/p/demo/v3vi7.I, so it runs read-only (take it as mut gno.land/p/demo/v3vi7.I): s<VPBlock(1,0)>.p.F 1
