// PKGPATH: gno.land/r/tests/vm/recoverfvpborrowwrite
package recoverfvpborrowwrite

import "gno.land/p/demo/tests/recoverfv"

// Twin of recover_fv_pborrow: the same route writing the library's object is
// refused. The function value runs read-only, and the library method on the
// library's own object stays read-only, so the refusal is recoverable.
func main(cur realm) {
	c := recoverfv.Shared()
	ops := []func(){func() { c.Inc() }}
	rec := func() (rec any) {
		defer func() { rec = recover() }()
		ops[0]()
		return
	}()
	println("refused:", rec)
}

// Output:
// refused: cannot modify object owned by another realm from library code (call a crossing function of the owning realm): c<VPBlock(1,0)>.n
