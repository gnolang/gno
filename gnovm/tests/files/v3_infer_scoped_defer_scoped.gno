// PKGPATH: gno.land/r/demo/v3infi
// GNO: 0.10
package v3infi

import "filetests/extern/v3iter"

var n int

// Nor a scoped parameter, through any number of locals.
func later(cb scoped func()) {
	f := func() { cb() }
	g := func() { f() }
	defer g()
}

func main(cur realm) {
	v3iter.Run(func() { later(func() { n++ }) })
	println("n:", n)
}

// Error:
// gno.land/r/demo/v3infi/v3_infer_scoped_defer_scoped.gno:11:16-18: gno 0.10: scoped value of type scoped func() cannot escape its lexical call frame (deferred closure capture of cb)
