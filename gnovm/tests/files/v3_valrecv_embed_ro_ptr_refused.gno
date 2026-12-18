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
// gno.land/p/demo/v3vr7/v3_valrecv_embed_ro_ptr_refused.gno:12:30-38: interrealm v3: incompatible mut/scoped qualifiers assigning read-only gno.land/p/demo/v3vr7.S to gno.land/p/demo/v3vr7.S
