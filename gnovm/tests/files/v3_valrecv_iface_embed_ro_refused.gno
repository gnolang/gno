// PKGPATH: gno.land/p/demo/v3vi5
// GNO: 0.10
package v3vi5

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

type O struct{ *S }
type I interface{ poke() }

func leak(s *S) { var a any = O{s}; a.(I).poke() }

func main() { s := &S{p: &T{F: 1}}; leak(s); println(s.p.F) }

// Error:
// gno.land/p/demo/v3vi5/v3_valrecv_iface_embed_ro_refused.gno:13:23-35: interrealm v3: cannot use gno.land/p/demo/v3vi5.O as interface {} through a read-only reference: its value-receiver methods expect its mut fields (use pointer receivers, or pass a mut reference)
