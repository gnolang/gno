// PKGPATH: gno.land/p/demo/v3vi3
// GNO: 0.10
package v3vi3

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

type I interface{ poke() }

func leak(s *S) {
	var i I = s
	i.poke()
}

func main() { s := &S{p: &T{F: 1}}; leak(s); println(s.p.F) }

// Error:
// gno.land/p/demo/v3vi3/v3_valrecv_iface_ptr_refused.gno:13:6-13: interrealm v3: cannot use *gno.land/p/demo/v3vi3.S as gno.land/p/demo/v3vi3.I through a read-only reference: its value-receiver methods expect its mut fields (use pointer receivers, or pass a mut reference)
