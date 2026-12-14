// PKGPATH: gno.land/r/forgenilmap
package forgenilmap

import "gno.land/r/tests/vm/forgezero"

func main(cur realm) {
	var d forgezero.Dict
	println(d["missing"].Execute(cross(cur)), forgezero.Count())
}

// Error:
// cannot allocate gno.land/r/tests/vm/forgezero.Cap in realm gno.land/r/forgenilmap

// TypeCheckError:
// gno.land/r/forgenilmap/zrealm_forge_nilmap.gno:7:6: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer)
