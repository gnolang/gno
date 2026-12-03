// PKGPATH: gno.land/r/zzc/keepstrangeriface
// GNO: 0.10
package keepstrangeriface

import "gno.land/r/zzc/keep_victim09"

func main(cur realm) {
	keep_victim09.AsSetter().Set(99)
}

// Error:
// cannot modify object owned by another realm from library code (call a crossing function of the owning realm): b<VPBlock(1,0)>.V
