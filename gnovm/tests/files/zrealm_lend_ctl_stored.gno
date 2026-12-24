// PKGPATH: gno.land/r/tests/vm/lendctlstored
package lendctlstored

var count int
var saved func()

func init() { saved = func() { count++ } }

func main(cur realm) {
	println(count)
	g := saved
	println(try(func() { g() }))
	println(count)
}

func try(fn func()) (r any) {
	defer func() { r = recover() }()
	fn()
	return nil
}

// Output:
// 0
// gno.land/r/tests/vm/lendctlstored's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): count
// 0
