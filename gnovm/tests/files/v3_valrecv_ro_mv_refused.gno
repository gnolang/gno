// PKGPATH: gno.land/p/demo/v3vr4
// GNO: 0.10
package v3vr4

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

func leak(s *S) {
	f := s.poke
	f()
}

func main() {
	s := &S{p: &T{F: 1}}
	leak(s)
	println(s.p.F)
}

// Error:
// gno.land/p/demo/v3vr4/v3_valrecv_ro_mv_refused.gno:11:7-13: gno 0.10: cannot use value-receiver method poke on read-only gno.land/p/demo/v3vr4.S: type gno.land/p/demo/v3vr4.S has mut fields (use a pointer receiver or a mut value)
