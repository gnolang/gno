// PKGPATH: gno.land/r/forgenamed
package forgenamed

import "gno.land/r/tests/vm/forgezero"

var Held forgezero.List

type MyDict forgezero.Dict

func main(cur realm) {
	Held = forgezero.GetL()
	println(len(Held))
	println(make(MyDict)["missing"].Execute(cross(cur)), forgezero.Count())
}

// Error:
// cannot allocate gno.land/r/tests/vm/forgezero.Cap in realm gno.land/r/forgenamed

// TypeCheckError:
// gno.land/r/forgenamed/zrealm_forge_named.gno:6:5: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer); gno.land/r/forgenamed/zrealm_forge_named.gno:8:6: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer); gno.land/r/forgenamed/zrealm_forge_named.gno:11:2: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer); gno.land/r/forgenamed/zrealm_forge_named.gno:11:9: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer)
