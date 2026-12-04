// PKGPATH: gno.land/r/demo/keepstrangeriface
// GNO: 0.10
package keepstrangeriface

import "gno.land/r/tests/vm/ifacevictim"

type setter interface {
	Set(string, any) bool
}

func main(cur realm) {
	var s setter = ifacevictim.Tree()
	s.Set("k", 1)
}

// Error:
// gno.land/r/demo/keepstrangeriface/v3_keep_stranger_iface_refused.gno:12:6-35: interrealm v3: cannot satisfy non-mut interface gno.land/r/demo/keepstrangeriface.setter with *gno.land/p/nt/avl/v0.Tree because method Set requires a mut receiver or takes a mut/scoped parameter (use mut gno.land/r/demo/keepstrangeriface.setter)
