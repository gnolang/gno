// PKGPATH: gno.land/r/test/curcallrefexpr
package curcallrefexpr

// Preprocessing must not evaluate the &x receiver of a cur-call: neverCalled
// never runs, so staticeval.Bump must not either.

import "gno.land/r/tests/vm/staticeval"

type T struct{ n int }

func (*T) M(cur realm) {}

func neverCalled(cur realm) {
	(&T{n: staticeval.Bump()}).M(cur)
}

func main(cur realm) {
	println(staticeval.Bumps())
}

// Output:
// 0
