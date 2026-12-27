// PKGPATH: gno.land/p/demo/v3af1
// GNO: 0.10
package v3af1

type T struct{ F int }

// A func that returns a read-only pointer may not be asserted back
// as one that returns a writable pointer.
func leak(ro *T) {
	var f func() *T = func() *T { return ro }
	var a any = f
	g := a.(func() mut *T)
	g().F = 9
}

func main() { t := &T{F: 1}; leak(t); println(t.F) }

// Error:
// func() *gno.land/p/demo/v3af1.T is not of type func() mut *gno.land/p/demo/v3af1.T
