// PKGPATH: gno.land/p/demo/v3vr3
// GNO: 0.10
package v3vr3

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

func leak(m map[string]S) { m["a"].poke() }

func main() {
	t := &T{F: 1}
	leak(map[string]S{"a": {p: t}})
	println(t.F)
}

// Error:
// gno.land/p/demo/v3vr3/v3_valrecv_ro_map_refused.gno:10:29-42: interrealm v3: incompatible mut/scoped qualifiers assigning read-only gno.land/p/demo/v3vr3.S to gno.land/p/demo/v3vr3.S
