// PKGPATH: gno.land/p/demo/v3vr7
// GNO: 0.10
package v3vr7

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

type O struct{ *S }

func leak(s *S) { x := O{s}; x.poke() }

func main() { s := &S{p: &T{F: 1}}; leak(s); println(s.p.F) }

// Error:
// gno.land/p/demo/v3vr7/v3_valrecv_embed_ro_ptr_refused.gno:12:30-38: gno 0.10: cannot use value-receiver method poke on read-only gno.land/p/demo/v3vr7.S: type gno.land/p/demo/v3vr7.S has mut fields (use a pointer receiver or a mut value)
