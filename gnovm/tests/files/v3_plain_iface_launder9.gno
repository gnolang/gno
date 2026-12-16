// PKGPATH: gno.land/r/demo/v3pil9
// GNO: 0.10
package v3pil9

import (
	"filetests/extern/v3pibox"
	"filetests/extern/v3pilib"
)

var box = &v3pibox.Box{V: 1}

// gno 0.9 code calling it through a plain interface for a gno 0.10 realm
// runs it read-only too.
func main(cur realm) {
	v3pilib.Process9(box)
	println(box.V)
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): b<VPBlock(1,0)>.V
