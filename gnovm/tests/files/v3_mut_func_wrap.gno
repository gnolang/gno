// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func one() int { return 1 }

func main(cur realm) {
	n := 0
	var f mut func() int = func() int { n += one(); return n }
	f()
	println(f())
}

// Output:
// 2
