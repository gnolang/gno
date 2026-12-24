// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

type box struct{ n int }

func bump(v mut any) mut func() { return func() { v.(mut *box).n++ } }

func main(cur realm) {}

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_realm_assert.gno:7:51-63: gno 0.10: cannot perform mutable type assertion v.(mut *gno.land/r/demo/mutfn.box) in a read-only function (only allowed in a crossing function or /p/ library function)
