// PKGPATH: gno.land/p/demo/v3vr1
// GNO: 0.10
package v3vr1

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

func leak(s *S) { s.poke() }

func main() {
	s := &S{p: &T{F: 1}}
	leak(s)
	println(s.p.F)
}

// Error:
// gno.land/p/demo/v3vr1/v3_valrecv_ro_ptr_refused.gno:10:19-27: interrealm v3: incompatible mut/scoped qualifiers assigning read-only gno.land/p/demo/v3vr1.S to gno.land/p/demo/v3vr1.S
