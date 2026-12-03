// PKGPATH: gno.land/r/zzc/eve2
package eve2

import "gno.land/r/zzc/rvb2"

func main(cur realm) {
	rvb2.Each(cross(cur), rvb2.Touch)
	println("V:", rvb2.V())
}

// Error:
// interrealm v3: cannot assert mut *gno.land/p/zzc/lib2.Box: object is owned by another realm
