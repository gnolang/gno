// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

var saved mut func() int

func Render(p string) int { return saved() }
func main(cur realm)      { println(Render("")) }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_rocall.gno:7:36-43: gno 0.10: cannot call saved here: calling it changes its own state, and it is read-only here
