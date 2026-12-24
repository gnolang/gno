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
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): v.N
