// PKGPATH: gno.land/r/demo/v3funcvar
// GNO: 0.10
package v3funcvar

import "filetests/extern/v3iter"

var secret = 1

var gf = v3iter.Run

// A func local set only to 0.10 /p/ functions lends their mode to its callback.
func do(cur realm, rev bool) {
	var iter func(scoped func())
	if rev {
		iter = v3iter.Run2
	} else {
		iter = v3iter.Run
	}
	iter(func() { secret += 10 })
}

func main(cur realm) {
	do(cur, true)
	println(secret)
}

// Output:
// 21
