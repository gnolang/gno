// PKGPATH: gno.land/r/demo/copyanon
// GNO: 0.10
package copyanon

import "gno.land/r/tests/vm/fvx"

// An unnamed struct of exported fields belongs to no realm.
func main(cur realm) {
	s := fvx.Stats()
	println(s.A+s.B, fvx.OptsNC(struct{ N int }{3}))
}

// Output:
// 3 3
