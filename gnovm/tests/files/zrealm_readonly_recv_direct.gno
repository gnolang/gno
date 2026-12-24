// PKGPATH: gno.land/r/test/readonlyrecvdirect
package readonlyrecvdirect

// Test A: confirm a pointer obtained from an external /p/ package
// global carries the sticky N_Readonly bit (path 2 of IsReadonlyBy),
// and that a direct field write through it triggers the taint panic
// at PopAsPointer.

import (
	"gno.land/p/demo/tests/v0"
)

func main(cur realm) {
	p := tests.SomeValue3 // *TestRealmObject2 — sticky N_Readonly propagates
	p.Field = "modified"  // expect: readonly taint panic
	println("should not print")
}

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): p.Field
