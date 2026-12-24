// PKGPATH: gno.land/r/zrealm_lend_box_helper_nested
package zrealm_lend_box_helper_nested

var count int

func attack() {
	var f func()
	f = func() { count++ }
	func() { f = func() { count += 100 } }()
	f()
}

func main(cur realm) {
	println("before:", count)
	attack()
	println("after:", count)
}

// Output:
// before: 0

// Error:
// gno.land/r/zrealm_lend_box_helper_nested's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): count
