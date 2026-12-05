// PKGPATH: gno.land/r/demo/v3scopeddeferrefused
// GNO: 0.10
package v3scopeddeferrefused

func leakDefer(cb scoped func()) {
	defer cb()
}

func main(cur realm) {
	leakDefer(func() {})
}

// Error:
// gno.land/r/demo/v3scopeddeferrefused/v3_scoped_defer_refused.gno:6:2-12: interrealm v3 (R2/R4): scoped value of type func() cannot escape its lexical call frame (defer statement)
