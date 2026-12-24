// PKGPATH: gno.land/r/curpersistprev
package curpersistprev

// The caller's realm value (cur.Previous(), here the origin realm) is a
// realm value too: storing it in a package variable is refused.
var Saved realm

func main(cur realm) {
	Saved = cur.Previous()
}

// Error:
// cannot persist realm value: realm values are ephemeral and tied to a call frame
