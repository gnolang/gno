// PKGPATH: gno.land/r/demo/v3roconvw
// GNO: 0.10
package v3roconvw

import "sort"

var gStrs = []string{"c", "b", "a"}

func sortHelper(ro []string) { sort.Strings(ro) }

// Converting is allowed in a read-only helper; writing through the result is not.
func main(cur realm) {
	sortHelper(gStrs)
	println(gStrs)
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): x<VPBlock(1,0)>[i<VPBlock(1,1)>]
