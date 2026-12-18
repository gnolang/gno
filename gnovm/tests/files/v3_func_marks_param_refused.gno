// PKGPATH: gno.land/p/demo/v3fm2
// GNO: 0.10
package v3fm2

type T struct{ F int }

func ro(p *T) int { return p.F }

func main() {
	// Nor a stricter view of a parameter.
	var g func(mut *T) int = ro
	println(g(&T{F: 1}))
}

// Error:
// gno.land/p/demo/v3fm2/v3_func_marks_param_refused.gno:11:6-29: interrealm v3: incompatible mut/scoped qualifiers assigning func(*gno.land/p/demo/v3fm2.T) int to func(mut *gno.land/p/demo/v3fm2.T) int
