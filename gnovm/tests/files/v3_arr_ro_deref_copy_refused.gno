// PKGPATH: gno.land/p/demo/arra
// GNO: 0.10
package arra

type T struct{ F int }

type S struct{ a [1]mut *T }

func leak(p *[1]mut *T) { x := *p; x[0].F = 9 }
func main()             { t := &T{}; leak(&[1]mut *T{t}); println(t.F) }

// Error:
// gno.land/p/demo/arra/v3_arr_ro_deref_copy_refused.gno:9:36-42: interrealm v3: cannot mutate read-only reference x<VPBlock(1,1)>[(const (0 int))].F (requires mut qualifier)
