// PKGPATH: gno.land/r/demo/v3infh
// GNO: 0.10
package v3infh

import "filetests/extern/v3iter"

var n int

// As in `defer func() { ... }()`, what is deferred may not hold cur.
func bump(cur realm) { n++ }

var _ = v3iter.Run

func main(cur realm) {
	f := func() { bump(cur) }
	defer f()
	println("n:", n)
}

// Error:
// gno.land/r/demo/v3infh/v3_infer_scoped_defer_cur.gno:15:21-24: gno 0.10: scoped value of type realm cannot escape its lexical call frame (deferred closure capture of cur)
