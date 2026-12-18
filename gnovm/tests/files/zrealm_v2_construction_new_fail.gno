// PKGPATH: gno.land/r/bar
// MAXALLOC: 100000000
package bar

import "gno.land/r/tests/vm/crossrealm"

// new() on a foreign /r/-declared type from outside its declaring
// realm panics at the construction-time check (uverse new builtin).
// Authority cannot be forged via *T.

func main() {
	p := new(crossrealm.LocalStruct)
	println(p.A)
}

// Error:
// cannot allocate gno.land/r/tests/vm/crossrealm.LocalStruct in realm gno.land/r/bar

// TypeCheckError:
// gno.land/r/bar/zrealm_v2_construction_new_fail.gno:12:7: cannot hold a value of gno.land/r/tests/vm/crossrealm.LocalStruct outside its realm (use a pointer)
