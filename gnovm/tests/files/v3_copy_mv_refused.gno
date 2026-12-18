// PKGPATH: gno.land/r/demo/copymv
// GNO: 0.10
package copymv

import "gno.land/r/tests/vm/fvx"

// W's method set promotes fvx.T's value-receiver Val.
type W struct{ *fvx.T }

func run(f func() int) int { return f() }

func arg() int { return run(fvx.Ptr().Val) }

func ret() func() int { return fvx.Ptr().Val }

func promoted() int {
	w := W{fvx.Ptr()}
	f := w.Val
	return f()
}

func main(cur realm) {
	println(promoted())
}

// Error:
// cannot copy gno.land/r/tests/vm/fvx.T outside realm gno.land/r/tests/vm/fvx (use a pointer)

// TypeCheckError:
// gno.land/r/demo/copymv/v3_copy_mv_refused.gno:12:39: cannot hold a value of gno.land/r/tests/vm/fvx.T outside its realm: method Val keeps a copy of its receiver until called (call it directly, or inside a func literal); gno.land/r/demo/copymv/v3_copy_mv_refused.gno:14:42: cannot hold a value of gno.land/r/tests/vm/fvx.T outside its realm: method Val keeps a copy of its receiver until called (call it directly, or inside a func literal); gno.land/r/demo/copymv/v3_copy_mv_refused.gno:18:9: cannot hold a value of gno.land/r/tests/vm/fvx.T outside its realm: method Val keeps a copy of its receiver until called (call it directly, or inside a func literal)
