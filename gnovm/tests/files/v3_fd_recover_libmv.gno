// PKGPATH: gno.land/r/tests/vm/v3fdrecoverlibmv
// GNO: 0.10
package v3fdrecoverlibmv

import "gno.land/p/demo/tests/recoverfv"

func run(fn scoped func()) {
	defer func() {
		if r := recover(); r != nil {
			println("write:", r)
		}
	}()
	fn()
}

func main(cur realm) {
	h := &recoverfv.H{}
	println("rec:", recoverfv.Shared().RunAny(h.Try))
	run(func() { recoverfv.Shared().RunAny(recoverfv.Shared().Inc) })
	println("lib state:", recoverfv.Shared().N())
	println("OUTCOME caught")
}

// Output:
// rec: int is not of type string
// write: cannot modify object owned by another realm from library code (call a crossing function of the owning realm): c<VPBlock(1,0)>.n
// lib state: 0
// OUTCOME caught
