// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

var n int

func bad() mut func() { return func() { n++ } }
func main(cur realm)  { bad()() }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_global.gno:7:41-42: gno 0.10: cannot mutate realm global n in a read-only function (add cur realm parameter or pass mut data)
