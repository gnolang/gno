// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func twice(f scoped func(int)) { f(1); f(2) }

func main(cur realm) {
	n := 0
	add := mut func(i int) { n += i }
	add(10)
	twice(add)
	println(n)
}

// Output:
// 13
