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
// method Bump was called through plain interface filetests/extern/v3pibox.Bumper, so it runs read-only (take it as mut filetests/extern/v3pibox.Bumper): b<VPBlock(1,0)>.V
