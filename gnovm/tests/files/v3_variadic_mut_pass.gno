// PKGPATH: gno.land/r/demo/v3variadicmut
// GNO: 0.10
package v3variadicmut

// `mut ...T` makes the variadic slice writable; a spread argument must be mut,
// and the callee writes the caller's slice, as in Go.
func join(elem mut ...string) string {
	elem[0] = "/" + elem[0]
	out := ""
	for _, e := range elem {
		out += e
	}
	return out
}

func main(cur realm) {
	println(join("a", "b"))
	s := []string{"x", "y"}
	println(join(s...))
	println(s[0])
}

// Output:
// /ab
// /xy
// /x
