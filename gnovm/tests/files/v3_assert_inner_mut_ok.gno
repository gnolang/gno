// PKGPATH: gno.land/p/demo/v3af5
// GNO: 0.10
package v3af5

type T struct{ F int }

func run(p mut *T) {
	var a mut any = &mut []mut *T{p}
	xs := a.(mut *mut []mut *T)
	(*xs)[0].F = 9
	// A plain assertion reads through either spelling.
	println((*a.(*[]*T))[0].F, (*a.(*mut []mut *T))[0].F)
}

func main() { t := &T{F: 1}; run(t); println(t.F) }

// Output:
// 9 9
// 9
