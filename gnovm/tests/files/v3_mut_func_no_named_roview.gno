// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

type counter func() int

type box struct{ next mut counter }

func peek(b *box) int { var g mut counter = b.next; return g() }

func main(cur realm) {}

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_named_roview.gno:9:29-51: gno 0.10: cannot pass or assign read-only value of type read-only gno.land/r/demo/mutfn.counter where mut gno.land/r/demo/mutfn.counter is required
