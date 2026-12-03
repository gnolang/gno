// PKGPATH: gno.land/r/zzc/d2_09_to_010_refused
package d2_09_to_010_refused

import "gno.land/r/zzc/d2_v09_victim"

func main(cur realm) {
	d2_v09_victim.Each(cross(cur), d2_v09_victim.Touch)
}

// Error:
// interrealm v3: cannot assert mut *gno.land/p/zzc/lib2.Box: object is owned by another realm
