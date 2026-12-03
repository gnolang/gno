// PKGPATH: gno.land/r/zzc/d2_010_to_09_stays1
package d2_010_to_09_stays1

import "gno.land/r/zzc/d2_v10_victim"

func main(cur realm) {
	_ = revive(func() { d2_v10_victim.Each(cross(cur), d2_v10_victim.Touch) })
	println("V:", d2_v10_victim.V())
}

// Output:
// V: 1
