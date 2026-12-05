// PKGPATH: gno.land/r/demo/addrarrw
// GNO: 0.10
package addrarrw

import "gno.land/r/tests/vm/fvx"

// A pointer into another realm's array cannot write.
func main(cur realm) {
	q := &fvx.Arr[1]
	q.N = 9
}

// Error:
// gno.land/r/demo/addrarrw/v3_copy_addr_arr_write.gno:10:2-5: interrealm v3: cannot mutate read-only reference q<VPBlock(1,1)>.N (requires mut qualifier)
