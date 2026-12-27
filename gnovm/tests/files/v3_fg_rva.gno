// PKGPATH: gno.land/r/zzc/rva
// GNO: 0.10
package rva

type Box struct{ V int }

func (b mut *Box) set(v int) { b.V = v }

type setter interface{ mut set(int) }

var box = &Box{V: 1}

func Touch() {
	var s setter = box
	s.set(42)
}
func Each(cur realm, f func()) { f() }
func V() int                   { return box.V }

func main(cur realm) {
	println("V:", V())
}

// Error:
// gno.land/r/zzc/rva/v3_fg_rva.gno:15:2-11: gno 0.10: cannot call mut method set on read-only gno.land/r/zzc/rva.setter (requires mut gno.land/r/zzc/rva.setter)
