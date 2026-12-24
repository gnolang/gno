// PKGPATH: gno.land/r/test/curcallownvarmethodexternal
package curcallownvarmethodexternal

// A cur-call of a method on this package's variable is still evaluated at
// preprocess, and rejected there by the method's type.

import "gno.land/r/tests/vm/staticeval"

var o staticeval.Obj

func main(cur realm) {
	o.Hit(cur)
}

// Error:
// gno.land/r/test/curcallownvarmethodexternal/zrealm_curcall_static_eval_ownvar_method_external.gno:12:2-12: cannot cur-call to external realm function gno.land/r/tests/vm/staticeval.o<VPBlock(3,0)>.Hit from gno.land/r/test/curcallownvarmethodexternal
