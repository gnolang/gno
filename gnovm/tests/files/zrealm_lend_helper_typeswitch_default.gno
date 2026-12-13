// PKGPATH: gno.land/r/zrealm_lend_helper_typeswitch_default
package zrealm_lend_helper_typeswitch_default

var count int

func bump() { count++ }

var saved func() = bump

// The type-switch variable holds an outside function: reusing its name in a
// later := must not turn the earlier call into a local-helper call.
func run(x any) {
	switch f := x.(type) {
	default:
		_ = f
	case func():
		f()
		f, g := func() {}, func() {}
		g()
		f()
	}
}

func main(cur realm) {
	defer func() { println(recover()); println("after:", count) }()
	run(saved)
}

// Output:
// gno.land/r/zrealm_lend_helper_typeswitch_default's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): count<~VPBlock(3,0)>
// after: 0
