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
// method Bump was reached through a plain interface, so it runs read-only (call it through a mut interface in gno 0.10 code; an embedded interface field needs mut too): b<VPBlock(1,0)>.V
