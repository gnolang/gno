package gnolang

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestV3GuardsLoadBearing pins every core runtime and static guard in the
// interrealm write-isolation stack with a minimal, surgical contrast test where
// disabling that specific guard causes its subtest to fail.
func TestV3GuardsLoadBearing(t *testing.T) {
	// 1. v3AssertMarksOK: TypeID ignores mut/scoped marks; v3AssertMarksOK blocks
	// dropping inner mut on func params or widening inner RO to mut on slices/funcs.
	t.Run("guard_v3AssertMarksOK", func(t *testing.T) {
		got1 := icbRunWarmAndCold(t,
			icbPkg{"gno.land/p/gb1/lib", "0.10", `
type T struct{ N int }
func Set(p mut *T) { p.N = 99 }
`},
			icbPkg{"gno.land/r/gb1/bank", "0.10", `
import "gno.land/p/gb1/lib"
var g = &lib.T{N: 1}
var ro *lib.T = g
func Do(cur realm) int {
	var a any = lib.Set
	if f, ok := a.(func(*lib.T)); ok {
		f(ro)
		return g.N
	}
	switch f := a.(type) {
	case func(*lib.T):
		f(ro)
		return g.N
	}
	return -1
}
`})
		require.Equal(t, "ok: (-1 int)", got1)

		got2 := icbRunWarmAndCold(t,
			icbPkg{"gno.land/r/gb1b/bank", "0.10", `
type T struct{ N int }
var g = &T{N: 1}
var ro *T = g
func makeMut() mut func(p mut *T) {
	c := 0
	return func(p mut *T) { c++; p.N = 99 + c }
}
func Do(cur realm) int {
	var a mut any = makeMut()
	if f, ok := a.(mut func(*T)); ok {
		f(ro)
		return g.N
	}
	var b mut any = []*T{ro}
	switch xs := b.(type) {
	case mut []mut *T:
		xs[0].N = 99
		return g.N
	}
	return -1
}
`})
		require.Equal(t, "ok: (-1 int)", got2)
	})

	// 2. mutErasedCall: 0.9 bridge erases mut param on 0.10 /p/ function; calling
	// it from 0.10 must run read-only and refuse mutating stored state.
	t.Run("guard_mutErasedCall", func(t *testing.T) {
		got := icbRunWarmAndCold(t,
			icbPkg{"gno.land/p/gb2/lib", "0.10", `
type T struct{ N int }
func Set(p mut *T) { p.N = 99 }
`},
			icbPkg{"gno.land/p/gb2/h09", "0.9", `
import "gno.land/p/gb2/lib"
func Get() func(*lib.T) { return lib.Set }
`},
			icbPkg{"gno.land/r/gb2/bank", "0.10", `
import (
	"gno.land/p/gb2/lib"
	"gno.land/p/gb2/h09"
)
var g = &lib.T{N: 1}
var ro *lib.T = g
func Do(cur realm) int {
	f := h09.Get()
	f(ro)
	return g.N
}
`})
		require.Contains(t, got, "run: cannot modify")
	})

	// 3. m.Alloc realm ownership + checkMutAssertOwner on re-entrant crossing
	// where /p/ allocates a fresh object inside vic's crossing frame.
	t.Run("guard_mAlloc_and_checkMutAssertOwner_reentrant_plib", func(t *testing.T) {
		got := icbRunWarmAndCold(t,
			icbPkg{"gno.land/p/gb3/alloc", "0.10", `
type Cell struct{ N int }
func NewCell() mut *Cell { return &Cell{N: 10} }
`},
			icbPkg{"gno.land/p/gb3/box10", "0.10", `
type Holder struct{ M mut any }
func New() mut *Holder { return &Holder{} }
func (h mut *Holder) Put(v mut any) { h.M = v }
func (h mut *Holder) Get() mut any { return h.M }
`},
			icbPkg{"gno.land/p/gb3/bridge09", "0.9", `
import "gno.land/p/gb3/box10"
func Put(h *box10.Holder, v any) { h.Put(v) }
`},
			icbPkg{"gno.land/r/gb3/vic", "0.10", `
import "gno.land/p/gb3/alloc"
type Box struct{ C *alloc.Cell }
func (b mut *Box) Fill(cur realm) { b.C = alloc.NewCell() }
func Run(cur realm, step func(cur realm, b *Box)) int {
	b := &Box{}
	step(cross(cur), b)
	return b.C.N
}
`},
			icbPkg{"gno.land/r/gb3/atk", "0.10", `
import (
	"gno.land/p/gb3/alloc"
	"gno.land/p/gb3/box10"
	"gno.land/p/gb3/bridge09"
	"gno.land/r/gb3/vic"
)
func step(cur realm, b *vic.Box) {
	b.Fill(cross(cur))
	h := box10.New()
	bridge09.Put(h, b.C)
	c := h.Get().(mut *alloc.Cell)
	c.N = 999
}
func Do(cur realm) int {
	return vic.Run(cross(cur), step)
}
`})
		require.Contains(t, got, "run: gno 0.10: cannot assert mut")
		require.Contains(t, got, "owned by another realm")
	})

	// 4. stampCrossingValues is directly load-bearing for non-realm-allocated
	// fresh objects (ObjectID.PkgID is zero, e.g. /e/ MsgRun or transient fresh
	// values) where objectEffectiveOwner depends strictly on m.crossOwners.
	t.Run("guard_stampCrossingValues_zero_pkgid_fresh", func(t *testing.T) {
		m := NewMachineWithOptions(MachineOptions{})
		defer m.Release()

		pidA := PkgIDFromPkgPath("gno.land/r/gb4/a")
		pidB := PkgIDFromPkgPath("gno.land/r/gb4/b")
		m.Realm = NewRealm("gno.land/r/gb4/b")
		m.Realm.ID = pidB

		// Fresh unreal object with zero ObjectID (not realm-stamped by Alloc).
		av := &ArrayValue{List: []TypedValue{typedInt(1)}}
		require.True(t, av.GetObjectID().IsZero())
		require.False(t, av.GetIsReal())

		// Before Crossing Stamp: Fresh (unowned), so checkMutAssertOwner allows B.
		owner, owned := m.objectEffectiveOwner(av)
		require.False(t, owned)
		require.True(t, owner.IsZero())

		// Stamp as leaving A: now objectEffectiveOwner reports A and B's mut assert fails!
		tv := TypedValue{T: &SliceType{Elt: IntType, Mut: true}, V: &SliceValue{Base: av, Offset: 0, Length: 1, Maxcap: 1}}
		m.stampCrossingValues(pidA, tv)

		owner, owned = m.objectEffectiveOwner(av)
		require.True(t, owned)
		require.Equal(t, pidA, owner)
		require.NotEmpty(t, checkMutAssertOwnerErr(m, &tv), "B must not mut-assert an object stamped by A")
	})

	// 5. assertLentParams: dynamic lending through a 0.10 interface must refuse
	// both (a) a 0.9 concrete method whose parameter is unscoped (even if it only
	// stores the callback without calling it yet), and (b) a foreign 0.10 realm's
	// concrete method (Law B2: scoped callbacks cannot be lent across realms).
	t.Run("guard_assertLentParams_dynamic_var", func(t *testing.T) {
		// (a) 0.9 package stores the callback without calling it; without
		// assertLentParams this would succeed and let 0.9 capture a scoped func.
		got09 := icbRunWarmAndCold(t,
			icbPkg{"gno.land/p/gb5a/iface10", "0.10", `
type Runner interface { Run(cb scoped func()) }
`},
			icbPkg{"gno.land/p/gb5a/lib09", "0.9", `
import "gno.land/p/gb5a/iface10"
type Impl struct{}
func (Impl) Run(f func()) { _ = f }
func Get() iface10.Runner { return Impl{} }
`},
			icbPkg{"gno.land/r/gb5a/bank", "0.10", `
import "gno.land/p/gb5a/lib09"
var n int
func Do(cur realm) int {
	r := lib09.Get()
	r.Run(func() { n = 99 })
	return 1
}
`})
		require.Contains(t, got09, "run:")
		require.Contains(t, got09, "scoped")

		// (b) Foreign 0.10 realm passes an unexported interface method value of
		// type func(scoped func()) inside `any` to bank.Take; without
		// assertLentParams (Law B2), the foreign realm's method would invoke
		// bank's scoped callback and mutate bank.n.
		gotOther := icbRunWarmAndCold(t,
			icbPkg{"gno.land/r/gb5b/bank", "0.10", `
var n int
func Take(cur realm, x any) int {
	x.(func(scoped func()))(func() { n = 99 })
	return n
}
`},
			icbPkg{"gno.land/r/gb5b/other", "0.10", `
import "gno.land/r/gb5b/bank"
type it interface{ each(cb scoped func()) }
type E struct{}
func (E) each(cb scoped func()) { cb() }
var me it = E{}
func Do(cur realm) int {
	return bank.Take(cross(cur), me.each)
}
`})
		require.Contains(t, gotOther, "run:")
		require.Contains(t, gotOther, "another realm's function")
		require.NotEqual(t, "ok: (99 int)", gotOther)
	})

	// 6. S3 copies, S5 recover/panic, and evaluation-order preservation for scoped
	// closures alongside side-effecting sibling arguments.
	t.Run("guard_S3_S5_copies_recover_and_eval_order", func(t *testing.T) {
		// *ro shallow copy cannot expose mut field
		gotCopy := icbRunWarmAndCold(t,
			icbPkg{"gno.land/r/gb6a/bank", "0.10", `
type U struct{ N int }
type T struct{ Next mut *U }
var u = &U{N: 1}
var ro *T = &T{Next: u}
func Do(cur realm) int {
	y := *ro
	y.Next.N = 99
	return u.N
}
`})
		require.Contains(t, gotCopy, "deploy gno.land/r/gb6a/bank:")

		// append(ro[:1], 99) cannot overwrite shared backing array
		gotApp := icbRunWarmAndCold(t,
			icbPkg{"gno.land/r/gb6b/bank", "0.10", `
var s = []int{1, 2, 3}
var ro []int = s
func Do(cur realm) int {
	_ = append(ro[:1], 99)
	return s[1]
}
`})
		require.Contains(t, gotApp, "deploy gno.land/r/gb6b/bank:")

		// panic(ro) -> recover().(mut *T) refused at deploy
		gotRec := icbRunWarmAndCold(t,
			icbPkg{"gno.land/r/gb6c/bank", "0.10", `
type T struct{ N int }
var g = &T{N: 1}
var ro *T = g
func Do(cur realm) (out int) {
	defer func() {
		r := recover()
		if p, ok := r.(mut *T); ok { p.N = 99 }
		out = g.N
	}()
	panic(ro)
}
`})
		require.Contains(t, gotRec, "deploy gno.land/r/gb6c/bank:")

		// 0.9 capture+panic+recover+replay loses loan
		got09Rec := icbRunWarmAndCold(t,
			icbPkg{"gno.land/p/gb6d/lib", "0.9", `
type Box struct{ F func() }
func CaptureAndPanic(b *Box, f func()) { b.F = f; panic("boom") }
`},
			icbPkg{"gno.land/r/gb6d/bank", "0.9", `
import "gno.land/p/gb6d/lib"
var n int
func Do(cur realm) int {
	b := &lib.Box{}
	func() {
		defer func() { recover() }()
		lib.CaptureAndPanic(b, func() { n = 99 })
	}()
	b.F()
	return n
}
`})
		require.Contains(t, got09Rec, "run: gno.land/r/gb6d/bank's code is read-only here")

		// Left-to-right eval order with scoped closure + side-effecting sibling arg
		gotEval := icbRunWarmAndCold(t,
			icbPkg{"gno.land/p/gb6e/lib", "0.10", `
func Ap(cb scoped func(int), x int) { cb(x) }
`},
			icbPkg{"gno.land/r/gb6e/bank", "0.10", `
import "gno.land/p/gb6e/lib"
var n int
func bump(cur realm) int { n += 10; return 5 }
func Do(cur realm) int {
	lib.Ap(func(x int) { n += x }, bump(cur))
	return n
}
`})
		require.Equal(t, "ok: (15 int)", gotEval)
	})
}
