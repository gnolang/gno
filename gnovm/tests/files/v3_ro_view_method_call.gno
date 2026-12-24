// PKGPATH: gno.land/p/demo/rovd6
// GNO: 0.10
package rovd6

type T struct{ f int }

func (t mut *T) set(v int) { t.f = v }

type S struct{ p mut *T }

func leak(s *S) { x := *s; x.p.set(9); g := x.p.set; g(10) }
func main()     { s := &S{p: &T{f: 1}}; leak(s); println(s.p.f) }

// Error:
// gno.land/p/demo/rovd6/v3_ro_view_method_call.gno:11:28-38: gno 0.10: cannot call mut method set on read-only *gno.land/p/demo/rovd6.T (requires mut *gno.land/p/demo/rovd6.T)
