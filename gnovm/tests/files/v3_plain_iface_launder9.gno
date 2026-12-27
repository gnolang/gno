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
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): b.V
