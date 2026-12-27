// PKGPATH: gno.land/p/demo/arrd
// GNO: 0.10
package arrd

type T struct{ F int }

type S struct{ a [1]mut *T }

func leak(s *S) { x := s.a; x[0].F = 9 }
func main()     { t := &T{}; leak(&S{a: [1]mut *T{t}}); println(t.F) }

// Error:
// gno.land/p/demo/arrd/v3_arr_ro_field_copy_refused.gno:9:29-35: gno 0.10: cannot mutate read-only reference x[0].F (requires mut qualifier)
