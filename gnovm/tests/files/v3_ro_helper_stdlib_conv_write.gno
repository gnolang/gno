// PKGPATH: gno.land/r/demo/v3roconvw
// GNO: 0.10
package v3roconvw

import "sort"

var gStrs = []string{"c", "b", "a"}

func sortHelper(ro []string) { sort.Strings(ro) }

// sort is gno 0.10, so passing a read-only slice to sort.Strings is refused at deploy time.
func main(cur realm) {
	sortHelper(gStrs)
	println(gStrs)
}

// Error:
// gno.land/r/demo/v3roconvw/v3_ro_helper_stdlib_conv_write.gno:9:32-48: gno 0.10: cannot pass or assign read-only value of type []string where mut []string is required
