// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func bad(f scoped func()) mut func() { return func() { f() } }
func main(cur realm)                 { bad(func() {})() }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_scoped.gno:5:56-57: gno 0.10: scoped value of type scoped func() cannot escape its lexical call frame (closure capture of f)
