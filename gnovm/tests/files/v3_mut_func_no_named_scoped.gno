// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

type cb scoped func()

func run(f mut cb) { f() }

func main(cur realm) {}

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_named_scoped.gno:7:16-18: mut gno.land/r/demo/mutfn.cb is not a type: mut applies only to a pointer, slice, map, interface or func type
