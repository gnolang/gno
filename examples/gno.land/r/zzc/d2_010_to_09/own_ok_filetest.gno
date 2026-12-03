// PKGPATH: gno.land/r/zzc/d2_010_to_09_ok
package d2_010_to_09_ok

import "gno.land/r/zzc/d2_v10_victim"

func main(cur realm) {
	println("V:", d2_v10_victim.WriteOwn(cross(cur), 42))
}

// Output:
// V: 42
