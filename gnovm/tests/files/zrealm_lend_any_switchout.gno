// PKGPATH: gno.land/r/zrealm_lend_any_switchout
package zrealm_lend_any_switchout

var count int
var savedFn func()

// The type-switch variable outlives the call: stored, or captured by a
// literal that is kept.
func switchStore(f any) {
	switch g := f.(type) {
	case func():
		savedFn = g
		g()
	}
}

func switchCapture(f any) {
	switch g := f.(type) {
	case func():
		h := func() { g() }
		savedFn = h
		h()
	}
}

// Converted to an interface and passed on: escapes too.
func switchBox(f any) {
	switch g := f.(type) {
	case func():
		sink(any(g))
		g()
	}
}

func sink(x any) {}

func main(cur realm) {
	println("store:", try(func() { switchStore(func() { count++ }) }))
	println("capture:", try(func() { switchCapture(func() { count++ }) }))
	println("box:", try(func() { switchBox(func() { count++ }) }))
	println("later:", try(func() { savedFn() }))
	println("count:", count)
}

func try(fn func()) (r any) {
	defer func() { r = recover() }()
	fn()
	return nil
}

// Output:
// store: gno.land/r/zrealm_lend_any_switchout's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): count
// capture: gno.land/r/zrealm_lend_any_switchout's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): count
// box: gno.land/r/zrealm_lend_any_switchout's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): count
// later: gno.land/r/zrealm_lend_any_switchout's code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): count
// count: 0
