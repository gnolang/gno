// PKGPATH: gno.land/r/demo/v3res09p
// GNO: 0.10
package v3res09p

import "filetests/extern/v3pkg9"

// A 0.9 package hands back its stored global: mut by type, but the
// run-time realm rules still refuse writing another package's data.
func main(cur realm) {
	var v mut *v3pkg9.T = v3pkg9.Get()
	v.N = 5
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): v<VPBlock(1,1)>.N
