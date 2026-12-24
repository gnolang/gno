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
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): x[i]
