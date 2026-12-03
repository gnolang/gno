// PKGPATH: gno.land/r/zzc/keepstrangerbound
// GNO: 0.10
package keepstrangerbound

import "gno.land/r/zzc/keep_victim09"

func main(cur realm) {
	keep_victim09.BoundSet()(99)
}

// Error:
// cannot modify object owned by another realm from library code (call a crossing function of the owning realm): b<VPBlock(1,0)>.V
