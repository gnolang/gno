// PKGPATH: gno.land/r/demo/v3inff
// GNO: 0.10
package v3inff

var n = 3

// Package variables are stored, so their literals are never inferred scoped.
var get = func() int { return n }

// A local inside a package initializer is.
var sum = func() int {
	t := 0
	add := func(i int) { t += i }
	add(1)
	add(2)
	return t
}()

func main(cur realm) {
	println(get(), sum)
}

// Output:
// 3 3
