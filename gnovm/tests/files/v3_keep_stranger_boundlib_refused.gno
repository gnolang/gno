// PKGPATH: gno.land/r/demo/keepstrangerbound
// GNO: 0.10
package keepstrangerbound

import "gno.land/r/tests/vm/ifacevictim"

func main(cur realm) {
	f := ifacevictim.Tree().Set
	f("k", 1)
}

// Error:
// gno.land/r/demo/keepstrangerbound/v3_keep_stranger_boundlib_refused.gno:8:7-29: gno 0.10: cannot take mut method value Set on read-only *gno.land/p/nt/avl/v0.Tree (requires mut *gno.land/p/nt/avl/v0.Tree)
