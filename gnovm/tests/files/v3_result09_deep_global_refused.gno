// PKGPATH: gno.land/r/demo/v3res09deepg
// GNO: 0.10
package v3res09deepg

import "filetests/extern/v3p09hold"

var gConst *v3p09hold.S = &v3p09hold.S{N: 1}

// A fresh argument holding a read-only reference is not pure either.
var gAlias = v3p09hold.InnerP(&v3p09hold.W{P: gConst})

func main(cur realm) {
	gAlias.N = 999
	println(gConst.N)
}

// Error:
// gno.land/r/demo/v3res09deepg/v3_result09_deep_global_refused.gno:13:2-10: interrealm v3: cannot mutate read-only reference gAlias<VPBlock(3,1)>.N (requires mut qualifier)
