// PKGPATH: gno.land/r/zzc/d2_010_to_09_refused
package d2_010_to_09_refused

import "gno.land/r/zzc/d2_v10_victim"

func main(cur realm) {
	d2_v10_victim.Each(cross(cur), d2_v10_victim.Touch)
}

// Error:
// cannot modify object owned by another realm from library code (call a crossing function of the owning realm): b<VPBlock(1,0)>.V
