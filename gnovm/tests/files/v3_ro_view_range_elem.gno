// PKGPATH: gno.land/p/demo/rovc3
// GNO: 0.10
package rovc3

type T struct{ f int }
type S struct{ p mut *T }

func leak(ps []S) {
	for _, x := range ps {
		x.p.f = 9
	}
}
func main() { t := &T{f: 1}; leak([]S{{p: t}}); println(t.f) }

// Error:
// gno.land/p/demo/rovc3/v3_ro_view_range_elem.gno:10:3-8: interrealm v3: cannot mutate read-only reference x<VPBlock(1,0)>.p.f (requires mut qualifier)
