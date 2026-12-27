// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

type Counter func() int

var saved mut Counter

func mk() mut Counter     { c := 0; return func() int { c++; return c } }
func Render(p string) int { return saved() }
func main(cur realm)      { saved = mk(); println(Render("")) }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_named_rocall.gno:10:36-43: gno 0.10: cannot call saved here: calling it changes its own state, and it is read-only here
