// PKGPATH: gno.land/r/zzc/rva
// GNO: 0.10
package rva

type Box struct{ V int }

func (b mut *Box) set(v int) { b.V = v }

type setter interface{ set(int) }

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
// gno.land/r/zzc/rva/v3_fg_rva.gno:14:6-20: interrealm v3: cannot satisfy non-mut interface gno.land/r/zzc/rva.setter with *gno.land/r/zzc/rva.Box because method set requires a mut receiver or takes a mut/scoped parameter (use mut gno.land/r/zzc/rva.setter)
