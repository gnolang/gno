// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

type T struct{ n int }

var g = &T{}

func bad() mut func() { p := g; return func() { p.n++ } }
func main(cur realm)  { bad()() }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_globalptr.gno:9:49-52: gno 0.10: cannot mutate read-only reference p.n (requires mut qualifier)
