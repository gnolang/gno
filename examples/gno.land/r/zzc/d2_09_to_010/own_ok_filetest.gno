// PKGPATH: gno.land/r/zzc/d2_09_to_010_ok
package d2_09_to_010_ok

import "gno.land/r/zzc/d2_v09_victim"

func main(cur realm) {
	println("V:", d2_v09_victim.WriteOwn(cross(cur), 42))
}

// Output:
// V: 42
