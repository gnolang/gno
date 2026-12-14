// PKGPATH: gno.land/p/demo/v3bma5
// GNO: 0.10
package v3bma5

var saved func()

// A scoped callback stays scoped inside the forwarded call of delete.
func lend(cb scoped func()) {
	delete(func() (mut map[int]int, int) { saved = cb; return map[int]int{}, 0 }())
}

func main() {
	n := 0
	lend(func() { n++ })
	println(n)
}

// Error:
// gno.land/p/demo/v3bma5/v3_builtin_multiarg_5.gno:9:49-51: interrealm v3 (R2/R4): scoped value of type func() cannot escape its lexical call frame (closure capture of cb)
