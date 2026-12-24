// PKGPATH: gno.land/p/demo/v3rde1
// GNO: 0.10
package v3rde1

type T struct{ F int }

// &(*r) has the run-time type of r: its element keeps its mut mark.
func set(ro *T) {
	p := &T{}
	r := &p
	pp := &(*r)
	var a mut any = pp
	q := a.(mut **T)
	*q = ro
	p.F = 99
}

func main() {
	t := &T{F: 1}
	set(t)
	println(t.F)
}

// Error:
// *mut *gno.land/p/demo/v3rde1.T is not of type mut **gno.land/p/demo/v3rde1.T
