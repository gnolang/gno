// PKGPATH: gno.land/r/fvdeferval
package fvdeferval

import "gno.land/r/tests/vm/fvx"

// A deferred direct call copies another realm's value receiver for that
// call only, as a direct call does (R3).
func main(cur realm) {
	p := fvx.Ptr()
	defer p.Val()
	defer fvx.Arr[1].Add(1)
	var i fvx.I = p
	defer i.Val()
	defer func() { println(p.Val()) }()
	println("ok")
}

// Output:
// ok
// 1

// TypeCheckError:
// gno.land/r/fvdeferval/zrealm_fv_defer_val.gno:10:10: cannot hold a value of gno.land/r/tests/vm/fvx.T outside its realm: method Val keeps a copy of its receiver until called (call it directly, or inside a func literal); gno.land/r/fvdeferval/zrealm_fv_defer_val.gno:11:19: cannot hold a value of gno.land/r/tests/vm/fvx.T outside its realm: method Add keeps a copy of its receiver until called (call it directly, or inside a func literal)
