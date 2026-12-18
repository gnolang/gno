// PKGPATH: gno.land/p/demo/rova5
// GNO: 0.10
package rova5

type T struct{ f int }

func (t mut *T) set(v int) { t.f = v }

type S struct{ t T }

func leak(ss []mut *S) { ss[0].t.set(9) }
func main()            { s := &S{}; leak([]mut *S{s}); println(s.t.f) }

// Error:
// gno.land/p/demo/rova5/v3_ro_view_auto_addr.gno:11:26-40: interrealm v3: cannot mutate read-only reference &(ss<VPBlock(1,0)>[(const (0 int))].t).set (requires mut qualifier)
