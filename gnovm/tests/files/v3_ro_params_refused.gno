// PKGPATH: gno.land/r/demo/v3roprm
// GNO: 0.10
package v3roprm

import (
	"chain/params"

	"filetests/extern/v3prm"
	"filetests/extern/v3prmw"
)

var gCell = &v3prm.Cell{}

func viaErased() {
	defer func() { println("erased:", recover()) }()
	v3prmw.Fn(gCell)
}

// A mut function whose mark 0.9 code erased runs read-only: it sets no param.
func main(cur realm) {
	viaErased()
	v3prm.SetFlag(gCell)
	s, _ := params.GetString("flag")
	println("direct:", s)
}

// Output:
// erased: read-only code cannot set a realm param
// direct: set
