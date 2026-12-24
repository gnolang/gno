// PKGPATH: gno.land/p/demo/v3bma5
// GNO: 0.10
package v3bma5

// A scoped callback stays scoped inside the forwarded call of delete.
func lend(cb scoped func()) {
	var saved func()
	delete(func() (mut map[int]int, int) { saved = cb; return map[int]int{}, 0 }())
	_ = saved
}

func main() {
	n := 0
	lend(func() { n++ })
	println(n)
}

// Error:
// gno.land/p/demo/v3bma5/v3_builtin_multiarg_5.gno:8:41-46: gno 0.10: scoped value of type scoped func() cannot escape its lexical call frame (assignment to heap, global, or outer variable)
