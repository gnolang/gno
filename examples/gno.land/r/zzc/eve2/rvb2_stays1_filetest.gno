// PKGPATH: gno.land/r/zzc/eve2
package eve2

import "gno.land/r/zzc/rvb2"

func main(cur realm) {
	_ = revive(func() { rvb2.Each(cross(cur), rvb2.Touch) })
	println("V:", rvb2.V())
}

// Output:
// V: 1
