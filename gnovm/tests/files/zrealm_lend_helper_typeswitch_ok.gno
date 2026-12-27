// PKGPATH: gno.land/r/zrealm_lend_helper_typeswitch_ok
package zrealm_lend_helper_typeswitch_ok

var count int

// A helper declared inside a type-switch clause is still a local helper.
func run(x any) {
	switch f := x.(type) {
	case int:
		h := func() { count += f }
		h()
	}
}

func main(cur realm) {
	run(2)
	println("after:", count)
}

// Output:
// after: 2
