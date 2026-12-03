// PKGPATH: gno.land/r/zzc/d2_09_to_010_stays1
package d2_09_to_010_stays1

import "gno.land/r/zzc/d2_v09_victim"

func main(cur realm) {
	_ = revive(func() { d2_v09_victim.Each(cross(cur), d2_v09_victim.Touch) })
	println("V:", d2_v09_victim.V())
}

// Output:
// V: 1
