// PKGPATH: gno.land/p/demo/rovc2
// GNO: 0.10
package rovc2

type T struct{ f int }
type S struct{ p mut *T }

func leak(ps []S) { ps[0].p.f = 9 }
func main()       { t := &T{f: 1}; leak([]S{{p: t}}); println(t.f) }

// Error:
// gno.land/p/demo/rovc2/v3_ro_view_slice_elem.gno:8:21-30: interrealm v3: cannot mutate read-only reference ps<VPBlock(1,0)>[(const (0 int))].p.f (requires mut qualifier)
