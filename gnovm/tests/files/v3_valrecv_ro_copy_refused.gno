// PKGPATH: gno.land/p/demo/v3vr2
// GNO: 0.10
package v3vr2

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

func leak(s *S) {
	x := *s
	x.poke()
}

func main() {
	s := &S{p: &T{F: 1}}
	leak(s)
	println(s.p.F)
}

// Error:
// gno.land/p/demo/v3vr2/v3_valrecv_ro_copy_refused.gno:12:2-10: interrealm v3: incompatible mut/scoped qualifiers assigning read-only gno.land/p/demo/v3vr2.S to gno.land/p/demo/v3vr2.S
