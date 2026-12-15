// PKGPATH: gno.land/r/curpersistprevnested
package curpersistprevnested

// The origin realm value held in a field of a new object is refused when the
// object is stored, like any other realm value.
type Box struct{ R realm }

var B *Box

func main(cur realm) {
	B = &Box{R: cur.Previous()}
}

// Error:
// cannot persist realm value: realm values are ephemeral and tied to a call frame
