// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func one() int { return 1 }
func main(cur realm) {
	var f mut func() int = one
	println(f())
}

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_widen.gno:7:6-28: gno 0.10: cannot pass or assign read-only value of type func() int where mut func() int is required
