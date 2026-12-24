// PKGPATH: gno.land/r/t73/escape_lit
// A function literal may not return `cur`: it would outlive the call.
package escape_lit

func main(cur realm) {
	get := func() realm { return cur }
	println(get().PkgPath())
}

// Output:
// gno.land/r/t73/escape_lit

// TypeCheckError:
// gno.land/r/t73/escape_lit/zrealm_cur_escape_lit.gno:6:16: a function literal's result cannot hold a realm value: realm
