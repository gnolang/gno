// PKGPATH: gno.land/r/demo/addrvarw
// GNO: 0.10
package addrvarw

import "gno.land/r/tests/vm/fvx"

// ...and the pointer it gives cannot write.
func main(cur realm) {
	p := &fvx.Boxes
	(*p)[0] = 1
}

// Error:
// gno.land/r/demo/addrvarw/v3_addr_foreign_var_write.gno:10:2-9: interrealm v3: cannot mutate read-only reference *(p<VPBlock(1,1)>)[(const (0 int))] (requires mut qualifier)
