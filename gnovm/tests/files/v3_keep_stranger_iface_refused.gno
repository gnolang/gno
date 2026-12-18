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
// cannot modify object owned by another realm from library code (call a crossing function of the owning realm): tree<VPBlock(1,0)>.node
