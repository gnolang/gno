// PKGPATH: gno.land/r/zrealm_lend_variadic_redecl
package zrealm_lend_variadic_redecl

var count int

func attack() { run(func() { count++ }) }

// A variadic parameter reused by :=, called by index.
func run(gs ...func()) {
	gs[0]()
	gs, ok := []func(){}, true
	_ = ok
}

func main(cur realm) {
	println("before:", count)
	attack()
	println("after:", count)
}

// Output:
// before: 0

// Error:
// gno.land/r/zrealm_lend_variadic_redecl's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): count
