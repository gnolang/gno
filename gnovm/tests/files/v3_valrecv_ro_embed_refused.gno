// PKGPATH: gno.land/p/demo/v3vr5
// GNO: 0.10
package v3vr5

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

type O struct{ S }

func leak(o *O) { o.poke() }

func main() {
	o := &O{S{p: &T{F: 1}}}
	leak(o)
	println(o.p.F)
}

// Error:
// gno.land/p/demo/v3vr5/v3_valrecv_ro_embed_refused.gno:12:19-27: gno 0.10: cannot use value-receiver method poke on read-only gno.land/p/demo/v3vr5.S: type gno.land/p/demo/v3vr5.S has mut fields (use a pointer receiver or a mut value)
