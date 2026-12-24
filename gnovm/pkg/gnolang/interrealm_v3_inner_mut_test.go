package gnolang

import "testing"

// A writable reference keeps the marks of everything it reaches: two writable
// aliases must agree on them at every depth, in both directions (§6.2 rule 3).
// A read-only view may drop them, as it reads all below its top read-only.
func TestInterrealmV3WritableAliasSameMarks(t *testing.T) {
	const bad = "incompatible mut/scoped qualifiers"
	const ok = "ok: deployed"
	lib := func(src string) []icbPkg {
		return []icbPkg{{"gno.land/p/demo/lib", "0.10", "type T struct{ F int }\n" + src + "\n"}}
	}
	run := func(src string) []icbPkg {
		return []icbPkg{{"gno.land/r/demo/app", "0.10", "type T struct{ F int }\n" + src + "\n"}}
	}
	runGapCases(t, []gapCase{
		// Writable top, mut changed one level down: refused before and after.
		{"slice adds inner mut", lib("func f(w mut []*T) { var x mut []mut *T = w; _ = x }"), bad},
		{"slice drops inner mut", lib("func f(w mut []mut *T) { var x mut []*T = w; _ = x }"), bad},
		{"map value adds mut", lib("func f(m mut map[string][]int) { var x mut map[string]mut []int = m; _ = x }"), bad},
		{"slice of func adds mut param", lib("func f(w mut []func(*T)) { var x mut []func(mut *T) = w; _ = x }"), bad},
		{"slice of iface adds mut param", lib("func f(w mut []interface{ M(*T) }) { var x mut []interface{ M(mut *T) } = w; _ = x }"), bad},
		{"named slice adds inner mut", lib("type S []mut *T\nfunc f(w mut []*T) { var x mut S = w; _ = x }"), bad},
		// Writable top, mut changed below a read-only level: refused now.
		{"pointer to slice adds mut", lib("func f(p mut *[]*T) { var q mut *[]mut *T = p; _ = q }"), bad},
		{"pointer to slice drops mut", lib("func f(p mut *[]mut *T) { var q mut *[]*T = p; _ = q }"), bad},
		{"no-op conversion keeps marks", lib("func f(p mut *[]*T) mut *[]mut *T { return (*[]mut *T)(p) }"), bad},
		{"slice of slices adds mut", lib("func f(w mut [][]*T) { var x mut [][]mut *T = w; _ = x }"), bad},
		{"map of slices adds mut", lib("func f(m mut map[string][]*T) { var x mut map[string][]mut *T = m; _ = x }"), bad},
		{"pointer to struct adds mut", lib("func f(p mut *struct{ s []*T }) { var q mut *struct{ s []mut *T } = p; _ = q }"), bad},
		{"alias adds mut", lib("type A = []mut *T\nfunc f(p mut *[]*T) { var q mut *A = p; _ = q }"), bad},
		{"named conversion adds mut", lib("type S [][]mut *T\nfunc f(w mut [][]*T) int { x := S(w); return len(x) }"), bad},
		// Read-only views and same marks stay accepted.
		{"read-only view adds inner mut", lib("func f(w mut []*T) int { var x []mut *T = w; return len(x) }"), ok},
		{"read-only view of pointer to slice", lib("func f(p mut *[]*T) int { var q *[]mut *T = p; return len(*q) }"), ok},
		{"same marks", lib("type S []mut *T\nfunc f(p mut *[]mut *T) { var q mut *S = p; _ = q }"), ok},
		{"read-only element into writable slice", lib("func f(dst mut [][]mut *T, ro [][]mut *T) { dst = append(dst, ro[0]); _ = dst }"), ok},
		// At run time a mut assertion compares the same marks.
		{"mut assertion adds mut below", run("func Do(cur realm) int { p := new([]*T); var a mut any = p; if _, ok := a.(mut *[]mut *T); ok { return 1 }; return 0 }"), "ok: (0 int)"},
		{"mut assertion same marks", run("func Do(cur realm) int { p := new([]*T); var a mut any = p; if _, ok := a.(mut *[]*T); ok { return 1 }; return 0 }"), "ok: (1 int)"},
	})
}
