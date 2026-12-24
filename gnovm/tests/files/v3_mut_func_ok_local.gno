// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func main(cur realm) {
	next := counter()
	next()
	defer func() { println("deferred", next()) }()
	defer next()
	println(next(), next())
	a, b := counter(), counter()
	a()
	println(a(), b())
}

// Output:
// 2 3
// 2 1
// deferred 5
