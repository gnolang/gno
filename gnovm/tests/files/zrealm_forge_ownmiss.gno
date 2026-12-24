// PKGPATH: gno.land/r/forgeownmiss
package forgeownmiss

import "gno.land/r/tests/vm/forgezero"

// The owning realm's code may miss in its own map, also when another realm
// calls it.
func main(cur realm) {
	println(forgezero.Level("missing"))
}

// Output:
// 0
