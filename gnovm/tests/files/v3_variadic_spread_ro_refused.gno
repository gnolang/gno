// PKGPATH: gno.land/r/demo/v3variadicspreadro
// GNO: 0.10
package v3variadicspreadro

func join(elem mut ...string) string {
	elem[0] = "/" + elem[0]
	return elem[0]
}

// A read-only slice cannot be spread into a `mut ...T` parameter.
func relay(s []string) string {
	return join(s...)
}

func main(cur realm) {
	println(relay([]string{"x"}))
}

// Error:
// gno.land/r/demo/v3variadicspreadro/v3_variadic_spread_ro_refused.gno:12:9-19: interrealm v3: cannot pass or assign read-only value of type []string where ...string (mut) is required
