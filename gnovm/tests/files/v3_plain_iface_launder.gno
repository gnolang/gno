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
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): b.V
