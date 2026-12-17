// PKGPATH: gno.land/r/demo/v3res09f
// GNO: 0.10
package v3res09f

import "gno.land/r/tests/vm/lendpickvictim"

// A 0.9 realm's results stay read-only: it may hand back its stored data.
func main(cur realm) {
	var v mut *lendpickvictim.Vault = lendpickvictim.Get()
	v.N = 5
}

// Error:
// gno.land/r/demo/v3res09f/v3_result09_foreign_refused.gno:9:6-56: interrealm v3: cannot pass or assign read-only value of type *gno.land/r/tests/vm/lendpickvictim.Vault where *gno.land/r/tests/vm/lendpickvictim.Vault (mut) is required
