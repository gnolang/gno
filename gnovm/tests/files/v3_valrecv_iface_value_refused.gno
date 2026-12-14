// PKGPATH: gno.land/p/demo/v3vi1
// GNO: 0.10
package v3vi1

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

type I interface{ poke() }

func leak(s *S) {
	var i I = *s
	i.poke()
}

func main() { s := &S{p: &T{F: 1}}; leak(s); println(s.p.F) }

// Error:
// gno.land/p/demo/v3vi1/v3_valrecv_iface_value_refused.gno:13:6-14: interrealm v3: cannot use read-only gno.land/p/demo/v3vi1.S as gno.land/p/demo/v3vi1.I through a read-only reference: its value-receiver methods expect its mut fields (use pointer receivers, or pass a mut reference)
