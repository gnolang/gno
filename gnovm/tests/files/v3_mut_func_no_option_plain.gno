// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

type config struct{ name string }

func withName(s string) func(c mut *config) { return func(c mut *config) { c.name = s } }

func main(cur realm) {}

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_option_plain.gno:7:54-88: gno 0.10: read-only func literal cannot take mut or scoped parameter c of type mut *gno.land/r/demo/mutfn.config (use scoped func, or mut func if it is stored or returned)
