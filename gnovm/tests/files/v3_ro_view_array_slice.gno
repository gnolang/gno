// PKGPATH: gno.land/p/demo/rova3
// GNO: 0.10
package rova3

type T struct{ a [2]int }

func leak(ps []mut *T) { sl := ps[0].a[:]; sl[0] = 9 }
func main()            { t := &T{}; leak([]mut *T{t}); println(t.a[0]) }

// Error:
// gno.land/p/demo/rova3/v3_ro_view_array_slice.gno:7:44-49: interrealm v3: cannot mutate read-only reference sl<VPBlock(1,1)>[(const (0 int))] (requires mut qualifier)
