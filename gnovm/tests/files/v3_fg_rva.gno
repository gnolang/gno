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

// Output:
// V: 1
