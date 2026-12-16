// PKGPATH: gno.land/r/demo/v3pil
// GNO: 0.10
package v3pil

import (
	"filetests/extern/v3pibox"
	"filetests/extern/v3pilib"
)

var box = &v3pibox.Box{V: 1}

// A mut-receiver method reached through a plain interface runs read-only,
// whoever made the interface value.
func main(cur realm) {
	v3pilib.Process(box)
	println(box.V)
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): b<VPBlock(1,0)>.V
