// PKGPATH: gno.land/p/demo/v3vi2
// GNO: 0.10
package v3vi2

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

type I interface{ poke() }

func leak(s *S) {
	var a any = *s
	a.(I).poke()
}

func main() { s := &S{p: &T{F: 1}}; leak(s); println(s.p.F) }

// Error:
// gno.land/p/demo/v3vi2/v3_valrecv_iface_any_refused.gno:13:6-16: interrealm v3: cannot use read-only gno.land/p/demo/v3vi2.S as interface {} through a read-only reference: its value-receiver methods expect its mut fields (use pointer receivers, or pass a mut reference)
