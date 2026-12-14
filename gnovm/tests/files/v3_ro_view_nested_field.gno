// PKGPATH: gno.land/p/demo/rovc1
// GNO: 0.10
package rovc1

type T struct{ f int }
type In struct{ p mut *T }
type S struct{ in In }

func leak(s *S) { s.in.p.f = 9 }
func main()     { s := &S{in: In{p: &T{f: 1}}}; leak(s); println(s.in.p.f) }

// Error:
// gno.land/p/demo/rovc1/v3_ro_view_nested_field.gno:9:19-27: interrealm v3: cannot mutate read-only reference s<VPBlock(1,0)>.in.p.f (requires mut qualifier)
