// PKGPATH: gno.land/p/demo/rovc5
// GNO: 0.10
package rovc5

type T struct{ f int }
type S struct{ p mut *T }

func leak(m map[string]S) { m["a"].p.f = 9 }
func main()               { t := &T{f: 1}; leak(map[string]S{"a": {p: t}}); println(t.f) }

// Error:
// gno.land/p/demo/rovc5/v3_ro_view_map_elem.gno:8:29-39: interrealm v3: cannot mutate read-only reference m<VPBlock(1,0)>[(const ("a" string))].p.f (requires mut qualifier)
