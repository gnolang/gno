// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func main(cur realm) {
	c := 0
	var next mut func() int = func() int { c++; return c }
	add := mut func(i int) { c += i }
	add(5)
	println(next(), c)
}

// Output:
// 6 6
