// PKGPATH: gno.land/r/zrealm_iface_ownpkg_indirect
package zrealm_iface_ownpkg_indirect

import "gno.land/p/demo/tests/ifaceself2"

var count int

// A /p/ library calling its own package's method through an interface is
// trusted, even when this realm imports that package only indirectly.
func main(cur realm) {
	ifaceself2.Run(&count)
	println("count:", count)
}

// Output:
// count: 1
