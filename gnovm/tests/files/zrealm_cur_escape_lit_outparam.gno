// PKGPATH: gno.land/r/t73/escape_lit_outparam
// A function literal cannot return a callable whose parameter carries a realm value out.
package escape_lit_outparam

func main(cur realm) {
	makeFill := func() func(*realm) {
		return func(out *realm) { *out = cur }
	}
	var r realm
	makeFill()(&r)
	println(r.PkgPath())
}

// Output:
// gno.land/r/t73/escape_lit_outparam

// TypeCheckError:
// gno.land/r/t73/escape_lit_outparam/zrealm_cur_escape_lit_outparam.gno:6:21: a function literal's result cannot hold a realm value: func(*realm)
