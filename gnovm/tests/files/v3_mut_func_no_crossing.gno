// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

var f mut func(cur realm)

func main(cur realm) {}

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_crossing.gno:5:11-26: gno 0.10: a crossing func type cannot be mut: it already writes its realm
