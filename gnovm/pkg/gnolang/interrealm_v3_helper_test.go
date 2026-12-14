package gnolang

import (
	"strings"
	"testing"
)

// An unexported realm function that takes cur may take and return mut; it
// can only be called by name with cur (ADR D6).
func TestInterrealmV3PrivateCurHelper(t *testing.T) {
	const (
		pre = "type U struct{ F int }\n\nvar users = map[string]mut *U{\"a\": &U{}}\nvar one = &U{}\n\n"
		get = "func get(cur realm) mut *U { return one }\n"
		reg = "type reg struct{}\n\nvar r = &reg{}\n\nfunc (r *reg) get(cur realm) mut *U { return one }\n"
		val = "takes cur and takes or returns mut; it can only be called by name with cur, not with cross or as a value"
	)
	do := func(body string) string { return "func Do(cur realm) int { " + body + "; return one.F }\n" }
	cases := []struct{ name, body, want string }{
		// Accepted: called by name with cur.
		{"returns_mut", "func find(cur realm, k string) mut *U { return users[k] }\nfunc Do(cur realm) int { find(cur, \"a\").F = 7; return users[\"a\"].F }\n", "ok: (7 int)"},
		{"takes_mut", "func set(cur realm, u mut *U, v int) { u.F = v }\n" + do("set(cur, one, 5)"), "ok: (5 int)"},
		{"method", reg + do("r.get(cur).F = 3"), "ok: (3 int)"},
		{"promoted_method", reg + "type outer struct{ *reg }\n\nvar o = &outer{r}\n" + do("o.get(cur).F = 8"), "ok: (8 int)"},
		{"two_results", "func two(cur realm) (mut *U, mut *U) { return one, one }\n" + do("a, b := two(cur); a.F = 1; b.F = 2"), "ok: (2 int)"},
		{"mut_any_result", "var tree = map[string]mut any{\"a\": one}\nfunc ga(cur realm, k string) mut any { return tree[k] }\n" + do("ga(cur, \"a\").(mut *U).F = 5"), "ok: (5 int)"},
		{"from_lent_callback", get + "func each(cb scoped func()) { cb() }\n" + do("each(func() { get(cur).F = 6 })"), "ok: (6 int)"},
		// Refused: any other use of the helper.
		{"cross_call", get + do("get(cross(cur)).F = 7"), val},
		{"local_value", get + do("f := get; f(cur).F = 7"), val},
		{"method_cross_call", reg + do("r.get(cross(cur)).F = 7"), val},
		{"takes_mut_cross_call", "func set(cur realm, u mut *U, v int) { u.F = v }\n" + do("set(cross(cur), one, 7)"), val},
		{"takes_mut_local_value", "func set(cur realm, u mut *U, v int) { u.F = v }\n" + do("f := set; _ = f"), val},
		{"takes_mut_package_value", "func set(cur realm, u mut *U, v int) { u.F = v }\nvar G any = set\n" + do("_ = G"), val},
		{"package_value", get + "var G any = get\n" + do("_ = G"), val},
		{"argument", get + "func take(f any) {}\n" + do("take(get)"), val},
		{"result", get + "func Leak() any { return get }\n" + do("_ = 1"), val},
		{"conversion", get + do("a := any(get); _ = a"), val},
		{"slice_literal", get + do("a := []any{get}; _ = a"), val},
		{"struct_literal", get + do("a := struct{ f any }{f: get}; _ = a"), val},
		{"nil_compare", get + do("if get != nil { one.F = 1 }"), val},
		{"method_value", reg + do("f := r.get; _ = f"), val},
		{"method_expr", reg + do("f := (*reg).get; _ = f"), val},
		{"method_expr_package_value", reg + "var G any = (*reg).get\n" + do("_ = G"), val},
		// Refused: the boundary and the type rules are unchanged.
		{"exported_func", "func Get(cur realm) mut *U { return one }\n" + do("_ = 1"), "(Law B1): exported realm function/crossing signature Get cannot return mut type"},
		{"exported_method", "type Reg struct{}\n\nfunc (r *Reg) Get(cur realm) mut *U { return one }\n" + do("_ = 1"), "(Law B1): exported realm function/crossing signature Get cannot return mut type"},
		{"func_literal", do("f := func(cur realm) mut *U { return one }; f(cur).F = 2"), "(Law B1): exported realm function/crossing signature func literal cannot return mut type"},
		{"type_decl", "type H func(cur realm) mut *U\n" + do("_ = 1"), "(Law B1): exported realm function/crossing signature H cannot return mut type"},
		{"interface_method", reg + "type I interface{ get(cur realm) mut *U }\n" + do("var i I = r; i.get(cur).F = 4"), "(Law B1): exported realm function/crossing signature I cannot return mut type"},
		{"without_cur", "func find(k string) mut *U { return users[k] }\n" + do("find(\"a\").F = 7"), "cannot pass or assign read-only value"},
		{"stale_realm_arg", get + "func mid(n int, rlm realm) { get(rlm).F = n }\n" + do("mid(4, cur)"), "only `cur` or `cross(rlm)` are allowed as the first argument to a crossing function"},
		{"scoped_param", "func run(cur realm, cb scoped func()) { cb() }\n" + do("run(cur, func() {})"), "Law B2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := icbRun(icbPkg{"gno.land/r/demo/vic", "0.10", pre + tc.body})
			if !strings.Contains(got, tc.want) {
				t.Fatalf("got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}
