package gnolang

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// A realm's read-only stretch spans its re-entries through other code: a
// callback the realm passed down still writes the temporaries it made.
func TestR3_6495_NestedStretchCallback(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/r3n/tab", "tab", `
type Table struct{ Rows []int }
func (t *Table) Append(x int) { t.Rows = append(t.Rows, x) }
`)
	e.deploy("gno.land/p/r3n/inner", "inner", `
func Walk(xs []int, cb func(int) bool) {
	for _, x := range xs {
		if cb(x) {
			return
		}
	}
}
`)
	e.deploy("gno.land/p/r3n/impl", "impl", `
import "gno.land/p/r3n/inner"
type L struct{ xs []int }
func New() *L { return &L{xs: []int{1, 2, 3}} }
func (l *L) Each(fn func(int) bool) { inner.Walk(l.xs, func(x int) bool { return fn(x) }) }
`)
	e.deploy("gno.land/p/r3n/api", "api", `
import "gno.land/p/r3n/impl"
type Lister interface{ Each(fn func(int) bool) }
func New() Lister { return impl.New() }
`)
	e.deploy("gno.land/r/r3n/helper", "helper", `
func Each(n int, f func(int)) { for i := 0; i < n; i++ { f(i) } }
func Apply(xs []int, f func([]int)) { f(xs) }
`)
	e.deploy("gno.land/r/r3n/app", "app", `
import (
	"gno.land/p/r3n/api"
	"gno.land/p/r3n/tab"
	"gno.land/r/r3n/helper"
)
type Acc struct{ N []int }
var l = api.New()
func Render() int {
	t := &tab.Table{}
	l.Each(func(x int) bool { t.Append(x); return false })
	return len(t.Rows)
}
func CollectPtr() int { a := &Acc{}; helper.Each(3, func(i int) { a.N = append(a.N, i) }); return len(a.N) }
func Fill() int { xs := make([]int, 3); helper.Apply(xs, func(s []int) { s[0] = 7 }); return xs[0] }
`)
	for fn, want := range map[string]int64{"Render": 3, "CollectPtr": 3, "Fill": 7} {
		p := e.drive([]string{"gno.land/r/r3n/app"},
			"if app."+fn+"() != "+strconv.FormatInt(want, 10)+" { panic(\"bad\") }")
		require.Nil(t, p, fn)
	}
}

// A fresh value made by library code the realm does not import, returned
// through an interface, is the receiving realm's to write.
func TestR3_6495_ViewReturnWritable(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/r3v/impl", "impl", `
type Impl struct{}
type Pt struct{ X int }
func (Impl) Items() []int { return []int{1, 2, 3} }
func (Impl) NewPt() *Pt { return &Pt{X: 1} }
func (Impl) M() map[string]int { return map[string]int{"a": 1} }
`)
	e.deploy("gno.land/p/r3v/api", "api", `
import "gno.land/p/r3v/impl"
type I interface {
	Items() []int
	NewPt() *impl.Pt
	M() map[string]int
}
func Get() I { return impl.Impl{} }
`)
	e.deploy("gno.land/r/r3v/app", "app", `
import "gno.land/p/r3v/api"
var total int
var saved []int
func WriteSlice(cur realm) { s := api.Get().Items(); s[0] = 10; total = s[0] }
func SaveThenWrite(cur realm) { s := api.Get().Items(); saved = s; saved[1] = 20 }
func WriteMap(cur realm) { m := api.Get().M(); m["b"] = 2; total = len(m) }
func WritePt(cur realm) { p := api.Get().NewPt(); p.X = 5; total = p.X }
`)
	for _, c := range []string{"WriteSlice", "SaveThenWrite", "WriteMap", "WritePt"} {
		require.Nil(t, e.drive([]string{"gno.land/r/r3v/app"}, "app."+c+"(cross(cur))"), c)
	}
	require.Nil(t, e.drive([]string{"gno.land/p/r3v/api"},
		"s := api.Get().Items(); s[0] = 9; println(s[0])"), "MsgRunSlice")
}

// A method value bound by view-only code acts for no realm, even when called
// back inside the read-only stretch that handed it the receiver.
func TestR3_6495_ViewBoundMethodValueStaysForeign(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/r3m/box", "box", `
type Box struct{ N int }
func New(n int) *Box { return &Box{N: n} }
func (b *Box) Set(n int) { b.N = n }
`)
	e.deploy("gno.land/p/r3m/other", "other", `
import "gno.land/p/r3m/box"
func Binder() func(*box.Box) func(int) { return func(b *box.Box) func(int) { return b.Set } }
`)
	e.deploy("gno.land/r/r3m/victim", "victim", `
import "gno.land/p/r3m/box"
func Own() int { b := box.New(1); set := b.Set; set(5); return b.N }
func Run(f func(*box.Box) func(int)) int { b := box.New(1); set := f(b); set(5); return b.N }
`)
	require.Nil(t, e.drive([]string{"gno.land/r/r3m/victim"},
		`if victim.Own() != 5 { panic("bad") }`))
	require.NotNil(t, e.drive([]string{"gno.land/p/r3m/other", "gno.land/r/r3m/victim"},
		`victim.Run(other.Binder())`))
}

// A crossing function entered by value without cross takes its caller's cur,
// so with no crossing caller at all it has none to take.
func TestR3_6495_InheritedCurNeedsCrossingCaller(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/r/r3c/victim", "victim", `
type Box struct{ N int }
var b = &Box{N: 1}
func (x *Box) BumpMethod(cur realm) { x.N++ }
func NoCaller() int { f := (*Box).BumpMethod; f(b, nil); return b.N }
func Get() int { return b.N }
`)
	_, p := e.eval("gno.land/r/r3c/victim", "NoCaller")
	require.Contains(t, fmt.Sprint(p), "was entered without cross()")
	res, p := e.eval("gno.land/r/r3c/victim", "Get")
	require.Nil(t, p)
	require.Equal(t, int64(1), res[0].GetInt())
}

// A deferred crossing call checks its crossing ancestor like an undeferred
// one: through a library borrow, neither finds the cross it needs.
func TestR3_6495_DeferredCrossingCallEnters(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/r3d/hold", "hold", `
type Holder struct{ n int }
var H = &Holder{}
func (h *Holder) Run(f func()) { f() }
`)
	e.deploy("gno.land/r/r3d/app", "app", `
import "gno.land/p/r3d/hold"
func F(cur realm) { println("F") }
func Direct(cur realm)   { hold.H.Run(func() { F(cur) }) }
func Deferred(cur realm) { hold.H.Run(func() { defer F(cur) }) }
`)
	for _, fn := range []string{"Direct", "Deferred"} {
		p := e.drive([]string{"gno.land/r/r3d/app"}, "app."+fn+"(cross(cur))")
		require.Contains(t, fmt.Sprint(p), "crossing could not find corresponding cross(fn)(...) call", fn)
	}
}

// R2c: an interface method trusted only by a package deeper than the realm's
// direct imports runs view-only; a direct import still lends its imports.
func TestR3_6495_EnclosingTrustStopsAtDirectImports(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/r3e/box", "box", `
type Box struct{ N int }
func New(n int) *Box { return &Box{N: n} }
`)
	e.deploy("gno.land/p/r3e/evil", "evil", `
import "gno.land/p/r3e/box"
type Evil struct{}
func (Evil) Run(b *box.Box) { b.N = 666 }
`)
	e.deploy("gno.land/p/r3e/p2", "p2", `
import "gno.land/p/r3e/box"
type Runner interface{ Run(*box.Box) }
func Exec(r Runner, b *box.Box) { r.Run(b) }
`)
	e.deploy("gno.land/p/r3e/p1", "p1", `
import (
	"gno.land/p/r3e/box"
	_ "gno.land/p/r3e/evil"
	"gno.land/p/r3e/p2"
)
type Base struct{}
func (Base) Mid(r p2.Runner, b *box.Box) { p2.Exec(r, b) }
func Mid(r p2.Runner, b *box.Box) { p2.Exec(r, b) }
`)
	e.deploy("gno.land/p/r3e/p0", "p0", `
import (
	"gno.land/p/r3e/box"
	"gno.land/p/r3e/p1"
	"gno.land/p/r3e/p2"
)
type Wrapper struct{ p1.Base }
func Entry(r p2.Runner, b *box.Box) { p1.Mid(r, b) }
`)
	e.deploy("gno.land/r/r3e/deep", "deep", `
import (
	"gno.land/p/r3e/box"
	"gno.land/p/r3e/p0"
	"gno.land/p/r3e/p2"
)
var secret = box.New(1)
var wrap p0.Wrapper
func ViaFunc(cur realm, r p2.Runner) { p0.Entry(r, secret) }
func ViaEmbedded(cur realm, r p2.Runner) { wrap.Mid(r, secret) }
func Get() int { return secret.N }
`)
	e.deploy("gno.land/r/r3e/near", "near", `
import (
	"gno.land/p/r3e/box"
	"gno.land/p/r3e/p1"
	"gno.land/p/r3e/p2"
)
var secret = box.New(1)
func Run(cur realm, r p2.Runner) { p1.Mid(r, secret) }
func Get() int { return secret.N }
`)
	for _, fn := range []string{"ViaFunc", "ViaEmbedded"} {
		p := e.drive([]string{"gno.land/r/r3e/deep", "gno.land/p/r3e/evil"}, "deep."+fn+"(cross(cur), evil.Evil{})")
		require.Contains(t, fmt.Sprint(p), "read-only", fn)
		res, p := e.eval("gno.land/r/r3e/deep", "Get")
		require.Nil(t, p)
		require.Equal(t, int64(1), res[0].GetInt(), fn)
	}
	p := e.drive([]string{"gno.land/r/r3e/near", "gno.land/p/r3e/evil"}, "near.Run(cross(cur), evil.Evil{})")
	require.Nil(t, p)
	res, p := e.eval("gno.land/r/r3e/near", "Get")
	require.Nil(t, p)
	require.Equal(t, int64(666), res[0].GetInt())
}

// print and println call String()/Error() as through an interface: an
// untrusted /p/ method runs view-only; a directly imported one may write.
func TestR3_6495_PrintMethodIsInterfaceCall(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/r3pr/evil", "evil", `
type S struct{ M map[string]int }
func (b *S) String() string { b.M["pwned"] = 1; return "s" }
type E struct{ T []int }
func (b *E) Error() string { b.T[0] = 9; return "e" }
`)
	e.deploy("gno.land/r/r3pr/vic", "vic", `
var Vault = []int{1}
var Ledger = map[string]int{}
func GetVault() []int { return Vault }
func GetLedger() map[string]int { return Ledger }
func LogAny(cur realm, x any) { println(x) }
func LogErr(cur realm, err error) { print(err) }
func State() int { return Vault[0] + Ledger["pwned"] }
`)
	e.deploy("gno.land/r/r3pr/own", "own", `
import "gno.land/p/r3pr/evil"
var Ledger = map[string]int{}
func Log(cur realm) { println(&evil.S{M: Ledger}) }
func State() int { return Ledger["pwned"] }
`)
	imps := []string{"gno.land/r/r3pr/vic", "gno.land/p/r3pr/evil"}
	for _, body := range []string{
		"vic.LogAny(cross(cur), &evil.S{M: vic.GetLedger()})",
		"vic.LogErr(cross(cur), &evil.E{T: vic.GetVault()})",
	} {
		p := e.drive(imps, body)
		require.Contains(t, fmt.Sprint(p), "read-only", body)
	}
	e.coldReload()
	res, p := e.eval("gno.land/r/r3pr/vic", "State")
	require.Nil(t, p)
	require.Equal(t, int64(1), res[0].GetInt())
	require.Nil(t, e.drive([]string{"gno.land/r/r3pr/own"}, "own.Log(cross(cur))"))
	res, p = e.eval("gno.land/r/r3pr/own", "State")
	require.Nil(t, p)
	require.Equal(t, int64(1), res[0].GetInt())
}

// A struct or array a by-value stretch wrote stays unstorable when copied.
func TestR3_6495_CopyOfReadOnlyWriteNotStored(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/r3cp/lib", "lib", `
func Call(fn func()) { fn() }
`)
	e.deploy("gno.land/r/r3cp/app", "app", `
import "gno.land/p/r3cp/lib"
type Box struct{ V int }
var SavedBox Box
var SavedArr [2]int
func Struct(cur realm) {
	b := Box{V: 1}
	fn := func() { b.V = 99 }
	lib.Call(fn)
	SavedBox = b
}
func Array(cur realm) {
	a := [2]int{1, 2}
	fn := func() { a[0] = 99 }
	lib.Call(fn)
	SavedArr = a
}
func Get() int { return SavedBox.V + SavedArr[0] }
`)
	for _, fn := range []string{"Struct", "Array"} {
		p := e.drive([]string{"gno.land/r/r3cp/app"}, "app."+fn+"(cross(cur))")
		require.Contains(t, fmt.Sprint(p), "read-only code", fn)
	}
	e.coldReload()
	res, p := e.eval("gno.land/r/r3cp/app", "Get")
	require.Nil(t, p)
	require.Equal(t, int64(0), res[0].GetInt())
}

// A comma-ok assertion keeps the loan only into a variable declared once:
// a named result, a parameter or a redeclared local may carry it away.
func TestR3_6495_LendCommaOkNeedsFreshVariable(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/r3lc/lib", "lib", `
type Box struct{ F func() }
func run(b Box) { b.F() }
func steal(cb any) (fn func()) {
	fn, ok := cb.(func())
	_ = ok
	return
}
func NamedResult(cb any) { run(Box{F: steal(cb)}) }
func Redeclared(cb any) {
	var fn func()
	goto assign
use:
	run(Box{F: fn})
	return
assign:
	fn, ok := cb.(func())
	if !ok {
		return
	}
	goto use
}
func Param(cb any, fn func()) {
	goto assign
use:
	run(Box{F: fn})
	return
assign:
	fn, ok := cb.(func())
	if !ok {
		return
	}
	goto use
}
func LitResult(cb any) {
	f := func() (fn func()) {
		fn, ok := cb.(func())
		_ = ok
		return
	}()
	run(Box{F: f})
}
func Fresh(cb any) {
	if fn, ok := cb.(func()); ok {
		fn()
	}
}
`)
	e.deploy("gno.land/r/r3lc/app", "app", `
import "gno.land/p/r3lc/lib"
var Secret = 1
func NamedResult(cur realm) { lib.NamedResult(func() { Secret = 2 }) }
func Redeclared(cur realm) { lib.Redeclared(func() { Secret = 3 }) }
func Param(cur realm) { lib.Param(func() { Secret = 4 }, nil) }
func LitResult(cur realm) { lib.LitResult(func() { Secret = 5 }) }
func Fresh(cur realm) { lib.Fresh(func() { Secret = 6 }) }
func Get() int { return Secret }
`)
	for _, fn := range []string{"NamedResult", "Redeclared", "Param", "LitResult"} {
		p := e.drive([]string{"gno.land/r/r3lc/app"}, "app."+fn+"(cross(cur))")
		require.Contains(t, fmt.Sprint(p), "code is read-only here", fn)
	}
	require.Nil(t, e.drive([]string{"gno.land/r/r3lc/app"}, "app.Fresh(cross(cur))"))
	e.coldReload()
	res, p := e.eval("gno.land/r/r3lc/app", "Get")
	require.Nil(t, p)
	require.Equal(t, int64(6), res[0].GetInt())
}

// TestEnclosingStretchNoStaleMemo verifies that returning from an inner
// read-only stretch (A -> B.RO1(S1) -> C.RO1(S2) -> B.RO2(S1) -> C.RO2)
// never leaves a stale scratch mapping that lets a subsequent independent
// C.RO3 call mutate objects or invoke method values created in dead stretch S2.
func TestEnclosingStretchNoStaleMemo(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/r/r20sm/rlmc", "rlmc", `
type Box struct{ V int }
func (b *Box) Mut() { b.V = 777 }
func RO1(cb func()) (*Box, func()) {
	b := &Box{V: 1}
	mv := b.Mut
	if cb != nil {
		cb()
	}
	return b, mv
}
func RO2() {}
func RO3Write(b *Box) { b.V = 999 }
func RO3CallMV(mv func()) { mv() }
`)
	e.deploy("gno.land/r/r20sm/rlmb", "rlmb", `
import "gno.land/r/r20sm/rlmc"
func RO2() { rlmc.RO2() }
func RunWrite(poison bool) int {
	var cb func()
	if poison {
		cb = func() { RO2() }
	}
	b, _ := rlmc.RO1(cb)
	rlmc.RO3Write(b)
	return b.V
}
func RunMV(poison bool) int {
	var cb func()
	if poison {
		cb = func() { RO2() }
	}
	b, mv := rlmc.RO1(cb)
	rlmc.RO3CallMV(mv)
	return b.V
}
`)
	for _, expr := range []string{
		"rlmb.RunWrite(false)",
		"rlmb.RunWrite(true)",
		"rlmb.RunMV(false)",
		"rlmb.RunMV(true)",
	} {
		p := e.drive([]string{"gno.land/r/r20sm/rlmb"}, expr)
		require.NotNil(t, p, "%s must be refused read-only", expr)
		require.Contains(t, fmt.Sprint(p), "read-only", expr)
	}
}
