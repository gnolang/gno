// PKGPATH: gno.land/r/test/curcalldefermethodexternal
package curcalldefermethodexternal

// A deferred cur-call through a bound method is not evaluated at preprocess;
// the runtime check rejects it (machine.go, hence no file:line prefix). The
// gno 0.10 type check also refuses keeping another realm's value receiver.

import "gno.land/r/tests/vm/staticeval"

func main(cur realm) {
	defer staticeval.GetObj().Hit(cur)
}

// Error:
// cannot cur-call to external realm function gno.land/r/tests/vm/staticeval.Hit from gno.land/r/test/curcalldefermethodexternal

// TypeCheckError:
// gno.land/r/test/curcalldefermethodexternal/zrealm_curcall_static_eval_defer_method_external.gno:11:28: cannot hold a value of gno.land/r/tests/vm/staticeval.Obj outside its realm: method Hit keeps a copy of its receiver until called (call it directly, or inside a func literal)
