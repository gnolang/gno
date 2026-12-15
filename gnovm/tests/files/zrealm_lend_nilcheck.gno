// PKGPATH: gno.land/r/zrealm_lend_nilcheck
package zrealm_lend_nilcheck

var count int

func applyNil(fn func()) {
	if fn != nil {
		fn()
	}
}

func applyEq(fn func()) {
	if fn == nil {
		return
	}
	fn()
}

func apply(fn func()) { fn() }

func try(name string, f func()) {
	c := count
	defer func() { r := recover(); println(name, count-c, r != nil) }()
	f()
}

func main(cur realm) {
	try("plain apply", func() { apply(func() { count++ }) })
	try("nil-check !=", func() { applyNil(func() { count++ }) })
	try("nil-check ==", func() { applyEq(func() { count++ }) })
}

// Output:
// plain apply 1 false
// nil-check != 1 false
// nil-check == 1 false
