// PKGPATH: gno.land/r/demo/v3fvaddr
// GNO: 0.10
package v3fvaddr

import "filetests/extern/v3iter"

var secret = 1

var gf = v3iter.Run

// A func local whose address is taken is not trusted to lend its mode.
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

// Error:
// gno.land/r/demo/v3fvaddr/v3_func_var_addr_refused.gno:17:16-22: interrealm v3: cannot mutate package global secret in read-only or post-init /p/ mode
