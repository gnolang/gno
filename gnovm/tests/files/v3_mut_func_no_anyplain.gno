// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

var n int

func main(cur realm) {
	c := 0
	f := func() int { return c }
	var a mut any = f
	println(a.(mut func() int)())
}

// Error:
// func() int is not of type mut func() int
