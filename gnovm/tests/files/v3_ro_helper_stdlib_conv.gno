// PKGPATH: gno.land/r/demo/v3roconv
// GNO: 0.10
package v3roconv

import "sort"

var gStrs = []string{"a", "b", "c"}

type names []string

func checkHelper(ro []string) bool { return sort.StringsAreSorted(ro) }

func countHelper(ro []string) int { return len(names(ro)) }

// A read-only helper may convert a stored slice to read it.
func main(cur realm) {
	println(checkHelper(gStrs))
	println(countHelper(gStrs))
	println(sort.StringsAreSorted(gStrs))
}

// Output:
// true
// 3
// true
