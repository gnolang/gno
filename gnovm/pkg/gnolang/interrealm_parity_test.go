package gnolang

import (
	"fmt"
	"io"
	"testing"

	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

// evalGas evaluates expr in pkgPath and returns the results and gas used.
func (e *r2Env) evalGas(pkgPath, expr string) (res []TypedValue, gas int64) {
	e.t.Helper()
	gm := storetypes.NewGasMeter(100_000_000)
	m := NewMachineWithOptions(MachineOptions{
		PkgPath:  pkgPath,
		Store:    e.store,
		Output:   io.Discard,
		GasMeter: gm,
	})
	defer m.Release()
	x := m.MustParseExpr(expr)
	m.MaybeInjectCurForEval(x)
	res = m.Eval(x)
	return res, gm.GasConsumed()
}

// warmColdGas deploys pkgs (path, name, body triples) twice and runs expr on a
// warm store and on one with its object cache cleared; gas must match.
func warmColdGas(t *testing.T, pkgs [][3]string, pkgPath, expr string) (warm, cold []TypedValue) {
	t.Helper()
	run := func(cold bool) ([]TypedValue, int64) {
		e := newR2Env(t)
		for _, p := range pkgs {
			e.deploy(p[0], p[1], p[2])
		}
		if cold {
			e.store.ClearObjectCache()
		}
		return e.evalGas(pkgPath, expr)
	}
	warm, gw := run(false)
	cold, gc := run(true)
	require.Equal(t, gw, gc, "warm and cold gas differ for %s", expr)
	return warm, cold
}

// A stored slice or closure passed while a loan is live costs the same
// whether or not its objects are loaded.
func TestParity6495_LendWalksSkipStoredValues(t *testing.T) {
	lib := [3]string{"gno.land/p/par/lib", "lib", `
func WithCb(fn func(), s []any) int { fn(); return len(s) }
func Call(fn func()) { fn() }
func SinkSlice(s []func()) int { return len(s) }
func Escape(fn func()) func() { return fn }
`}
	t.Run("stored_slice_arg", func(t *testing.T) {
		app := [3]string{"gno.land/r/par/slice", "slice", `
import "gno.land/p/par/lib"
var Big = make([]any, 500)
var Count int
func Trigger(cur realm) int { return lib.WithCb(func() { Count++ }, Big) }
`}
		w, c := warmColdGas(t, [][3]string{lib, app}, app[0], "Trigger()")
		require.Equal(t, int64(500), w[0].GetInt())
		require.Equal(t, int64(500), c[0].GetInt())
	})
	t.Run("stored_funcs_appended", func(t *testing.T) {
		app := [3]string{"gno.land/r/par/funcs", "funcs", `
import "gno.land/p/par/lib"
var Saved []func()
var Count int
func init() {
	Saved = make([]func(), 50)
	for i := 0; i < 50; i++ {
		a, b := i, i+1
		Saved[i] = func() { _ = a + b }
	}
}
func Trigger(cur realm) int {
	out := 0
	lib.Call(func() {
		Count++
		var local []func()
		local = append(local, Saved...)
		out = lib.SinkSlice(local)
	})
	return out
}
`}
		w, _ := warmColdGas(t, [][3]string{lib, app}, app[0], "Trigger()")
		require.Equal(t, int64(50), w[0].GetInt())
	})
	t.Run("stored_closure_chain", func(t *testing.T) {
		app := [3]string{"gno.land/r/par/chain", "chain", `
import "gno.land/p/par/lib"
var Chain func()
var Count int
func init() {
	var f func() = func() {}
	for i := 0; i < 30; i++ {
		prev := f
		f = func() { prev() }
	}
	Chain = f
}
func Trigger(cur realm) int {
	lib.Call(func() {
		Count++
		_ = lib.Escape(Chain)
	})
	return Count
}
`}
		warmColdGas(t, [][3]string{lib, app}, app[0], "Trigger()")
	})
	t.Run("stored_slice_through_cross", func(t *testing.T) {
		relay := [3]string{"gno.land/r/par/relay", "relay", `
func Bounce(cur realm, s []func() int, cb func(realm, []func() int) int) int { return cb(cross(cur), s) }
`}
		app := [3]string{"gno.land/r/par/alias", "alias", `
import "gno.land/r/par/relay"
var SliceA = []func() int{nil}
var SliceB = SliceA
func Trigger(cur realm) int {
	return relay.Bounce(cross(cur), SliceB, func(cur realm, s []func() int) int { return len(s) })
}
`}
		w, _ := warmColdGas(t, [][3]string{relay, app}, app[0], "Trigger()")
		require.Equal(t, int64(1), w[0].GetInt())
	})
}

// A missed read of a nil map held by another realm's variable or struct field
// yields that realm's zero value, as for a non-nil map; a nil map the caller
// holds itself still cannot forge one.
func TestNilMap6495_MissedReadOfForeignNilMap(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/r/nilm/vic", "vic", `
type S struct{ n int }
func (s S) N() int { return s.n }
type Dict map[int]S
type Holder struct {
	NilM  map[int]S
	InitM map[int]S
}
var NilMap map[int]S
var NonNil = map[int]S{}
var GlobalHolder = Holder{InitM: map[int]S{}}
var Holders = []Holder{{InitM: map[int]S{}}}
var Box = &Holder{}
func GetHolderPtr() *Holder { return &GlobalHolder }
func OwnNil() int { return NilMap[0].N() }
`)
	e.deploy("gno.land/r/nilm/caller", "caller", `
import "gno.land/r/nilm/vic"
type Mine struct{ D vic.Dict }
var mine Mine
func NonNil() int        { return vic.NonNil[0].N() }
func Global() int        { return vic.NilMap[0].N() }
func Field() int         { return vic.GlobalHolder.NilM[0].N() }
func BoxField() int      { return vic.Box.NilM[0].N() }
func PtrFromGetter() int { p := vic.GetHolderPtr(); return p.NilM[0].N() }
func PtrToGlobal() int   { p := &vic.GlobalHolder; return p.NilM[0].N() }
func SliceElem() int     { return vic.Holders[0].NilM[0].N() }
func GetterCall() int    { return vic.GetHolderPtr().NilM[0].N() }
func OwnNil() int        { return vic.OwnNil() }
func LocalNil() int      { var d vic.Dict; return d[0].N() }
func OwnField() int      { return mine.D[0].N() }
`)
	for _, fn := range []string{"NonNil", "Global", "Field", "BoxField", "PtrFromGetter",
		"PtrToGlobal", "SliceElem", "GetterCall", "OwnNil"} {
		res, p := e.eval("gno.land/r/nilm/caller", fn)
		require.Nil(t, p, fn)
		require.Equal(t, int64(0), res[0].GetInt(), fn)
	}
	for _, fn := range []string{"LocalNil", "OwnField"} {
		_, p := e.eval("gno.land/r/nilm/caller", fn)
		require.Contains(t, fmt.Sprint(p), "cannot allocate gno.land/r/nilm/vic.S in realm gno.land/r/nilm/caller", fn)
	}
}

// A realm's cross call that panics under revive() run from its own view-only
// code keeps its writes (revive does not roll back yet): they must be stored.
func TestParity6495_ReviveKeepsUnwoundRealmWrites(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/r/rvk/ra", "ra", `
var Secret int
func MutateAndPanic(cur realm) { Secret += 999; panic("boom") }
func ViewRevive(_ int, r realm) any { return revive(func() { MutateAndPanic(cross(r)) }) }
func Read() int { return Secret }
`)
	e.deploy("gno.land/r/rvk/rb", "rb", `
import "gno.land/r/rvk/ra"
func FromView(cur realm) int { _ = ra.ViewRevive(0, cur); return ra.Read() }
`)
	run := func(expr string) int64 {
		m := NewMachineWithOptions(MachineOptions{PkgPath: "gno.land/r/rvk/rb",
			Store: e.store, Output: io.Discard, ReviveEnabled: true})
		defer m.Release()
		x := m.MustParseExpr(expr)
		m.MaybeInjectCurForEval(x)
		return m.Eval(x)[0].GetInt()
	}
	require.Equal(t, int64(999), run("FromView()"))
	e.coldReload()
	res, p := e.eval("gno.land/r/rvk/ra", "Read")
	require.Nil(t, p)
	require.Equal(t, int64(999), res[0].GetInt(), "cold node lost revived writes")
}

// A refused copy of another realm's value is a gno panic: recover() catches
// it, revive() returns its message, and both read and cost the same warm or cold.
func TestParity6495_CopyRefusalIsGnoPanic(t *testing.T) {
	rb := [3]string{"gno.land/r/cpr/rb", "rb", `
type E struct{ Msg string }
func (e E) Error() string { return e.Msg }
func Plain() error { return E{"boom"} }
func Cross(cur realm) error { return E{"boom"} }
func Fail(cur realm) { panic(E{"boom"}) }
func FailWrap(cur realm) { panic([1]any{E{"boom"}}) }
`}
	ra := [3]string{"gno.land/r/cpr/ra", "ra", `
import "gno.land/r/cpr/rb"
func Recover(cur realm) (got string) {
	defer func() { got = recover().(string) }()
	err := rb.Plain()
	_ = err
	return "none"
}
func RecoverCross(cur realm) (got string) {
	defer func() { got = recover().(string) }()
	err := rb.Cross(cross(cur))
	_ = err
	return "none"
}
func Revive(cur realm) any { return revive(func() { rb.Fail(cross(cur)) }) }
func ReviveWrap(cur realm) any { return revive(func() { rb.FailWrap(cross(cur)) }) }
`}
	want := "cannot copy gno.land/r/cpr/rb.E outside realm gno.land/r/cpr/rb (use a pointer)"
	for _, expr := range []string{"Recover()", "RecoverCross()"} {
		w, c := warmColdGas(t, [][3]string{rb, ra}, ra[0], expr)
		require.Equal(t, want, w[0].GetString(), expr)
		require.Equal(t, want, c[0].GetString(), expr)
	}
	run := func(expr string, cold bool) (string, int64) {
		e := newR2Env(t)
		e.deploy(rb[0], rb[1], rb[2])
		e.deploy(ra[0], ra[1], ra[2])
		if cold {
			e.store.ClearObjectCache()
		}
		gm := storetypes.NewGasMeter(100_000_000)
		m := NewMachineWithOptions(MachineOptions{PkgPath: ra[0], Store: e.store,
			Output: io.Discard, GasMeter: gm, ReviveEnabled: true})
		defer m.Release()
		x := m.MustParseExpr(expr)
		m.MaybeInjectCurForEval(x)
		res := m.Eval(x)
		return res[0].GetString(), gm.GasConsumed()
	}
	for _, expr := range []string{"Revive()", "ReviveWrap()"} {
		dw, gw := run(expr, false)
		dc, gc := run(expr, true)
		require.Equal(t, want, dw, expr)
		require.Equal(t, dw, dc, expr)
		require.Equal(t, gw, gc, expr)
	}
}

// Copying a stored struct that holds another realm's stored function values
// loads nothing and costs the same warm or cold.
func TestParity6495_CopyStoredFuncField(t *testing.T) {
	lib := [3]string{"gno.land/p/par/hold", "hold", `
type Holder struct { Tag int; F func() int }
`}
	src := [3]string{"gno.land/r/par/src", "src", `
import "gno.land/p/par/hold"
type S struct { X int }
func (s *S) Ping() int { return s.X }
var (
	inst     = &S{X: 7}
	SavedBMV = hold.Holder{Tag: 1, F: inst.Ping}
	SavedFn  = hold.Holder{Tag: 2, F: func() int { return inst.X }}
)
`}
	dst := [3]string{"gno.land/r/par/dst", "dst", `
import "gno.land/r/par/src"
func ReadOnly(cur realm) int {
	h1 := src.SavedBMV
	h2 := src.SavedFn
	return h1.Tag + h2.Tag
}
`}
	w, _ := warmColdGas(t, [][3]string{lib, src, dst}, dst[0], "ReadOnly()")
	require.Equal(t, int64(3), w[0].GetInt())

	e := newR2Env(t)
	for _, p := range [][3]string{lib, src, dst} {
		e.deploy(p[0], p[1], p[2])
	}
	e.store.ClearObjectCache()
	e.evalGas(dst[0], "ReadOnly()")
	srcID := PkgIDFromPkgPath(src[0])
	for id, oo := range e.store.(*defaultStore).cacheObjects {
		switch oo.(type) {
		case *FuncValue, *BoundMethodValue:
			if id.PkgID == srcID {
				t.Errorf("copy loaded stored function value %v %T", id, oo)
			}
		}
	}
}
