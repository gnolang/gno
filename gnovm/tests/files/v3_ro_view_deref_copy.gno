// PKGPATH: gno.land/p/demo/rovb8
// GNO: 0.10
package rovb8

type T struct{ f int }
type S struct{ p mut *T }

func leak(s *S) { x := *s; x.p.f = 9 }
func main()     { s := &S{p: &T{f: 1}}; leak(s); println(s.p.f) }

// Error:
// gno.land/p/demo/rovb8/v3_ro_view_deref_copy.gno:8:28-33: interrealm v3: cannot mutate read-only reference x<VPBlock(1,1)>.p.f (requires mut qualifier)
