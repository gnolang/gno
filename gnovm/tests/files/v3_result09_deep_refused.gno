// PKGPATH: gno.land/r/demo/v3res09deep
// GNO: 0.10
package v3res09deep

import "filetests/extern/v3p09hold"

var gConst *v3p09hold.S = &v3p09hold.S{N: 1}

// A mut argument whose 0.9 type holds a plain reference is not pure: the
// callee may hand that reference back, so the result stays read-only.
func main(cur realm) {
	w := &v3p09hold.W{}
	w.P = gConst
	q := v3p09hold.InnerP(w)
	q.N = 998
	println(gConst.N)
}

// Error:
// gno.land/r/demo/v3res09deep/v3_result09_deep_refused.gno:15:2-5: interrealm v3: cannot mutate read-only reference q<VPBlock(1,2)>.N (requires mut qualifier)
