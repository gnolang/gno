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
// gno.land/p/demo/v3vr3/v3_valrecv_ro_map_refused.gno:10:29-42: gno 0.10: cannot use value-receiver method poke on read-only gno.land/p/demo/v3vr3.S: type gno.land/p/demo/v3vr3.S has mut fields (use a pointer receiver or a mut value)
