// PKGPATH: gno.land/p/demo/rova2
// GNO: 0.10
package rova2

type T struct{ f int }

func leak(ps []mut *T) { q := &ps[0].f; *q = 9 }
func main()            { t := &T{f: 1}; leak([]mut *T{t}); println(t.f) }

// Error:
// gno.land/p/demo/rova2/v3_ro_view_addr_elem.gno:7:41-43: interrealm v3: cannot mutate read-only reference *(q<VPBlock(1,1)>) (requires mut qualifier)
