// PKGPATH: gno.land/p/demo/v3rde2
// GNO: 0.10
package v3rde2

type T struct{ F int }

// A pointer taken through &(*r) writes like r.
func main() {
	p := &T{F: 1}
	r := &p
	pp := &(*r)
	*pp = &T{F: 2}
	(*pp).F++
	var a mut any = pp
	q := a.(*mut *T)
	println(p.F, (*q).F)
}

// Output:
// 3 3
