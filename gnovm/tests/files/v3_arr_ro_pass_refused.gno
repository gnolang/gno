// PKGPATH: gno.land/p/demo/arrn
// GNO: 0.10
package arrn

type T struct{ F int }

type S struct{ a [1]mut *T }

func id(a [1]mut *T) [1]mut *T { return a }
func leak(p *[1]mut *T)        { id(*p)[0].F = 9 }
func main()                    { t := &T{}; leak(&[1]mut *T{t}); println(t.F) }

// Error:
// gno.land/p/demo/arrn/v3_arr_ro_pass_refused.gno:10:34-40: interrealm v3: incompatible mut/scoped qualifiers assigning [1]*read-only gno.land/p/demo/arrn.T to [1]mut *gno.land/p/demo/arrn.T
