// PKGPATH: gno.land/p/demo/arra
// GNO: 0.10
package arra

type T struct{ F int }

type S struct{ a [1]mut *T }

func leak(p *[1]mut *T) { x := *p; x[0].F = 9 }
func main()             { t := &T{}; leak(&[1]mut *T{t}); println(t.F) }

// Error:
// gno.land/p/demo/arra/v3_arr_ro_deref_copy_refused.gno:9:36-42: gno 0.10: cannot mutate read-only reference x[0].F (requires mut qualifier)
