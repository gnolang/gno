// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

type hook func(cur realm)

var h mut hook

func main(cur realm) {}

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_named_crossing.gno:7:11-15: mut gno.land/r/demo/mutfn.hook is not a type: mut applies only to a pointer, slice, map, interface or func type
