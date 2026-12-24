// PKGPATH: gno.land/p/demo/rovc2
// GNO: 0.10
package rovc2

type T struct{ f int }
type S struct{ p mut *T }

func leak(ps []S) { ps[0].p.f = 9 }
func main()       { t := &T{f: 1}; leak([]S{{p: t}}); println(t.f) }

// Error:
// gno.land/p/demo/rovc2/v3_ro_view_slice_elem.gno:8:21-30: gno 0.10: cannot mutate read-only reference ps[0].p.f (requires mut qualifier)
