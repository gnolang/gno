package gnolang

import (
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
	run := func(clear bool) ([]TypedValue, int64) {
		e := newR2Env(t)
		for _, p := range pkgs {
			e.deploy(p[0], p[1], p[2])
		}
		if clear {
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
}
