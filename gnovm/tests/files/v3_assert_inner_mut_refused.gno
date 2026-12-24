// PKGPATH: gno.land/p/demo/v3af4
// GNO: 0.10
package v3af4

type T struct{ F int }

// The owner check covers only the outer mark of a mut assertion; marks
// inside the type must already agree.
func leak(ro *T) {
	var a mut any = &[]*T{ro}
	xs := a.(mut *mut []mut *T)
	(*xs)[0].F = 9
}

func main() { t := &T{F: 1}; leak(t); println(t.F) }

// Error:
// *mut []*gno.land/p/demo/v3af4.T is not of type mut *mut []mut *gno.land/p/demo/v3af4.T
