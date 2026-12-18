// PKGPATH: gno.land/p/demo/v3vi4
// GNO: 0.10
package v3vi4

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

type O struct{ *S }
type I interface{ poke() }

func leak(o *O) {
	var a any = o
	a.(I).poke()
}

func main() { o := &O{&S{p: &T{F: 1}}}; leak(o); println(o.p.F) }

// Error:
// gno.land/p/demo/v3vi4/v3_valrecv_iface_embed_ptr_refused.gno:14:6-15: interrealm v3: cannot use *gno.land/p/demo/v3vi4.O as interface {} through a read-only reference: its value-receiver methods expect its mut fields (use pointer receivers, or pass a mut reference)
