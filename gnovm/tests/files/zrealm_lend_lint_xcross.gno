// PKGPATH: gno.land/r/lendlintxcross
package lendlintxcross

import "gno.land/r/tests/vm/fvshare"

var count int

// A literal passed to another realm's crossing function runs read-only.
func main(cur realm) {
	fvshare.Call(cross(cur), func() { count++ })
}

// Error:
// gno.land/r/lendlintxcross's code was entered without crossing and is read-only (call its crossing function): (const (ref(gno.land/r/lendlintxcross) package{})).count
