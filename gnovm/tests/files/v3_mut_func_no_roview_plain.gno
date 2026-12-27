// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

type box struct{ next mut func() int }

func take(b *box) func() int { return b.next }

func main(cur realm) {}

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_roview_plain.gno:7:32-45: gno 0.10: cannot use read-only mut func() int as func() int: calling it changes its own state, so its type must say mut func
