// PKGPATH: gno.land/p/demo/v3fm1
// GNO: 0.10
package v3fm1

type T struct{ F int }

func mk() mut *T { return &T{F: 1} }

func main() {
	// A func value keeps its exact marks: no read-only view of the result.
	var g func() *T = mk
	println(g().F)
}

// Error:
// gno.land/p/demo/v3fm1/v3_func_marks_assign_refused.gno:11:6-22: interrealm v3: incompatible mut/scoped qualifiers assigning func() mut *gno.land/p/demo/v3fm1.T to func() *gno.land/p/demo/v3fm1.T
