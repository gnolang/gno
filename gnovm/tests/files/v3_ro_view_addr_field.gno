// PKGPATH: gno.land/p/demo/rova1
// GNO: 0.10
package rova1

type T struct{ f int }
type S struct{ p mut *T }

func leak(s *S) { q := &s.p.f; *q = 9 }
func main()     { s := &S{p: &T{f: 1}}; leak(s); println(s.p.f) }

// Error:
// gno.land/p/demo/rova1/v3_ro_view_addr_field.gno:8:32-34: gno 0.10: cannot mutate read-only reference *q (requires mut qualifier)
