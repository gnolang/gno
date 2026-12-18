// PKGPATH: gno.land/r/t73/escape_lit_embed
// An interface that embeds `realm` is the realm type under another name.
package escape_lit_embed

type R interface{ realm }

func main(cur realm) {
	get := func() R { return cur }
	println(get().PkgPath())
}

// Output:
// gno.land/r/t73/escape_lit_embed

// TypeCheckError:
// gno.land/r/t73/escape_lit_embed/zrealm_cur_escape_lit_embed.gno:8:16: a function literal's result cannot hold a realm value: R
