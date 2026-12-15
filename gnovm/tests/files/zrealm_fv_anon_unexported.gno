// PKGPATH: gno.land/r/fvanonunexported
package fvanonunexported

import "gno.land/r/tests/vm/fvx"

func main(cur realm) {
	var x any = fvx.Hidden()
	println(x != nil)
}

// Error:
// cannot copy struct{n int} outside realm gno.land/r/tests/vm/fvx (use a pointer)

// TypeCheckError:
// gno.land/r/fvanonunexported/zrealm_fv_anon_unexported.gno:7:14: cannot hold a value of struct{n int} outside its realm (use a pointer)
