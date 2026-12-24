package gnolang

import (
	"strings"
	"testing"
)

// A type assertion compares mut/scoped marks below the top of a type. The
// value's type and the asserted type are separate objects here, as they are
// for any value read back from the store.
func TestInterrealmV3AssertMarks(t *testing.T) {
	t.Parallel()

	const (
		libP = "gno.land/p/demo/lib"
		appP = "gno.land/r/demo/vic"
		hdr  = `type I interface{ mut m() }
type X struct{ n int }
func (x mut *X) m() { x.n++ }
type T struct{ F int }
func bit(ok bool) string { if ok { return "1" }; return "0" }
`
	)
	app := func(body string) []icbPkg { return []icbPkg{{appP, "0.10", hdr + body}} }
	lib := icbPkg{libP, "0.10", `type T struct{ F int }
type Handler interface{ Handle(n int) }
type Item struct{ Name string; H mut Handler }
func Box(name string) any { return &Item{Name: name} }
func Mk() mut *T { return &T{} }
var Fn any = Mk
`}
	const impLib = "import \"" + libP + "\"\n"

	for _, tc := range []struct {
		name string
		pkgs []icbPkg
		want string
	}{
		{"a type holding a mut interface matches itself", app(`func Do(cur realm) string {
	var i mut I
	out := ""
	var a any = []mut I{}
	_, ok := a.([]mut I); out += bit(ok)
	a = map[string]mut I{}
	_, ok = a.(map[string]mut I); out += bit(ok)
	a = &i
	_, ok = a.(*mut I); out += bit(ok)
	a = [1]mut I{}
	_, ok = a.([1]mut I); out += bit(ok)
	a = struct{ f mut I }{}
	_, ok = a.(struct{ f mut I }); out += bit(ok)
	a = func(s []mut I) {}
	_, ok = a.(func([]mut I)); out += bit(ok)
	a = []mut I{}
	switch a.(type) { case []mut I: out += "1"; default: out += "0" }
	return out
}`), `ok: ("1111111" string)`},
		{"a read-only view narrows mut I to I, a writable one does not", app(`func Do(cur realm) string {
	var a any = []mut I{}
	_, ok := a.([]I)
	a = map[string]mut I{}
	_, ok2 := a.(map[string]I)
	a = func() mut []mut I { return nil }
	_, ok3 := a.(func() mut []I)
	a = func() mut I { return nil }
	_, ok4 := a.(func() I)
	return bit(ok) + bit(ok2) + bit(ok3) + bit(ok4)
}`), `ok: ("1100" string)`},
		{"a realm reads back its own stored record", app(`type Item struct{ name string; h mut I }
var items = map[string]any{}
func init() { items["a"] = &Item{name: "a", h: &X{}} }
func Do(cur realm) string { return items["a"].(*Item).name }`), `ok: ("a" string)`},
		{"a library record asserts to the library type", []icbPkg{lib, {appP, "0.10", impLib + `func Do(cur realm) string { return lib.Box("fresh").(*lib.Item).Name }`}}, `ok: ("fresh" string)`},
		{"gno 0.9 code asserts without marks", []icbPkg{lib, {appP, "0.9", impLib + `func Do(cur realm) bool { _, ok := lib.Fn.(func() *lib.T); return ok }`}}, `ok: (true bool)`},
		{"a read-only view does not need inner marks to agree", app(`func Do(cur realm) string {
	var a any = [1]mut []mut *T{}
	_, ok := a.([1]mut []*T)
	return bit(ok)
}`), `ok: ("1" string)`},
		{"an interface method may promise more than asked", app(`func Do(cur realm) string {
	var a any = []mut interface{ Get() mut *T }{}
	_, ok := a.([]mut interface{ Get() *T })
	a = []mut interface{ Get() *T }{}
	_, ok2 := a.([]mut interface{ Get() mut *T })
	return bit(ok) + bit(ok2)
}`), `ok: ("10" string)`},
		{"plain non-mut interface method cannot return mut", app(`func Do(cur realm) string {
	var a any = []interface{ Get() mut *T }{}
	_ = a
	return ""
}`), `read-only interface method Get cannot return mut *gno.land/r/demo/vic.T`},
		{"the address of a variable keeps its inferred marks", app(`func Do(cur realm) string {
	p := &T{}
	pp := &p
	var a mut any = pp
	_, ok := a.(mut *mut *T)
	_, ok2 := a.(mut **T)
	s := []mut *T{p}
	ps := &s
	a = ps
	_, ok3 := a.(mut *mut []mut *T)
	_, ok4 := a.(mut *[]*T)
	return bit(ok) + bit(ok2) + bit(ok3) + bit(ok4)
}`), `ok: ("1010" string)`},
		{"so a read-only pointer cannot be slipped into its slot", app(`var mine = &T{}
func ro() *T { return mine }
func Do(cur realm) int {
	p := &T{}
	pp := &p
	var x mut any = pp
	q := x.(mut **T)
	*q = ro()
	p.F = 7
	return mine.F
}`), "run: *mut *gno.land/r/demo/vic.T is not of type mut **gno.land/r/demo/vic.T"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := icbRun(tc.pkgs...); !strings.Contains(got, tc.want) {
				t.Errorf("got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}
