// PKGPATH: gno.land/r/demo/v3variadicmutb1
// GNO: 0.10
package v3variadicmutb1

// Law B1: an exported realm function cannot take a `mut ...T` parameter.
func Join(elem mut ...string) string {
	elem[0] = "/" + elem[0]
	return elem[0]
}

func main(cur realm) {
	println(Join("x"))
}

// Error:
// gno.land/r/demo/v3variadicmutb1/v3_variadic_mut_b1_refused.gno:6:1-9:2: interrealm v3 (Law B1): exported realm function/crossing signature Join cannot take mut parameter elem of type mut ...string
