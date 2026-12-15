// PKGPATH: gno.land/r/t73/escape_lit_iface_method
// An interface whose method returns `realm` carries a realm value by result.
package escape_lit_iface_method

type box struct{ r realm }

func (b box) Get() realm { return b.r }

type Getter interface{ Get() realm }

func main(cur realm) {
	get := func() Getter { return box{cur} }
	println(get().Get().PkgPath())
}

// Output:
// gno.land/r/t73/escape_lit_iface_method

// TypeCheckError:
// gno.land/r/t73/escape_lit_iface_method/zrealm_cur_escape_lit_iface_method.gno:12:16: a function literal's result cannot hold a realm value: Getter
