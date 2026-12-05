// PKGPATH: gno.land/r/demo/fvwrite
// GNO: 0.10
package fvwrite

import "gno.land/r/tests/vm/fvx"

// A crossing function cannot write another package's variable,
// through an index or a field either.
func main(cur realm) {
	fvx.Arr[0].N = 5
}

// Error:
// gno.land/r/demo/fvwrite/v3_write_foreign_var_elem.gno:10:2-9: interrealm v3: cannot mutate another package's variable fvx<VPBlock(2,0)>.Arr (only a crossing function of its own realm can)
