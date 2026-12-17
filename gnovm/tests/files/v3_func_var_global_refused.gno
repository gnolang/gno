// PKGPATH: gno.land/r/demo/v3fvglobal
// GNO: 0.10
package v3fvglobal

import "filetests/extern/v3iter"

var secret = 1

var gf = v3iter.Run

// A func local also set from a global is not trusted to lend its mode.
func do(cur realm, rev bool) {
	var iter func(scoped func())
	if rev {
		iter = gf
	} else {
		iter = v3iter.Run
	}
	iter(func() { secret += 10 })
}

func main(cur realm) {
	do(cur, true)
	println(secret)
}

// Error:
// gno.land/r/demo/v3fvglobal/v3_func_var_global_refused.gno:19:16-22: interrealm v3: cannot mutate package global secret in read-only or post-init /p/ mode
