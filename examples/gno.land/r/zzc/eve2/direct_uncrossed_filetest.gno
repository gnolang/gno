// PKGPATH: gno.land/r/zzc/eve2
package eve2

import "gno.land/r/zzc/rv1"

func main(cur realm) {
	rv1.Reset()
	println("V:", rv1.V())
}

// Error:
// gno.land/r/zzc/rv1's code was entered without crossing and is read-only (call its crossing function): box<~VPBlock(3,1)>.V
