// PKGPATH: gno.land/r/demo/v3fvaddr
// GNO: 0.10
package v3fvaddr

import "filetests/extern/v3iter"

var secret = 1

var gf = v3iter.Run

// Wherever the local got its func, the call checks the one it enters.
func do(cur realm, rev bool) {
	var iter func(scoped func())
	p := &iter
	*p = v3iter.Run2
	iter = v3iter.Run
	iter(func() { secret += 10 })
}

func main(cur realm) {
	do(cur, true)
	println(secret)
}

// Output:
// 11
