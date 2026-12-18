// PKGPATH: gno.land/p/demo/arrc
// GNO: 0.10
package arrc

type T struct{ F int }

type S struct{ a [1]mut *T }

func leak(s *S) { s.a[0].F = 9 }
func main()     { t := &T{}; leak(&S{a: [1]mut *T{t}}); println(t.F) }

// Error:
// gno.land/p/demo/arrc/v3_arr_ro_field_refused.gno:9:19-27: interrealm v3: cannot mutate read-only reference s<VPBlock(1,0)>.a[(const (0 int))].F (requires mut qualifier)
