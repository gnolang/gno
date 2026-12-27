package gnolang

import (
	"io"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

func TestR2_6580_Q1_ROCopyPlaceAndConsensusFork(t *testing.T) {
	const boxLibP = "gno.land/p/r2q1/boxlib"
	boxLib := icbPkg{boxLibP, "0.10", `type Box struct{ P mut *int }
type MutSlice []mut *int
type Holder struct{ S MutSlice }
type Getter interface{ Get() mut *int }
func New(n int) mut *Box { x := n; return &Box{P: &x} }
func (b mut *Box) Get() mut *int { return b.P }
func (b *Box) Read() int { return *b.P }
`}
	const imp = "import \"" + boxLibP + "\"\n"
	cases := []gapCase{
		{"R2-6580-1: &cp of RO Box cannot box into mut any", []icbPkg{boxLib, {
			"gno.land/r/r2q1/a1", "0.10", imp + `
var g = boxlib.New(42)
func ro() *boxlib.Box { return g }
func Do(cur realm) int {
	cp := *ro()
	p := &cp
	var ma mut any = p
	_ = ma
	return 1
}`}}, "cannot pass or assign read-only value"},

		{"R2-6580-2: cp := *ro; cp.Get() refused (avl.Tree GetMut shape)", []icbPkg{boxLib, {
			"gno.land/r/r2q1/a2", "0.10", imp + `
var g = boxlib.New(42)
func ro() *boxlib.Box { return g }
func Do(cur realm) int {
	cp := *ro()
	p := cp.Get()
	*p = 0
	return g.Read()
}`}}, "cannot call mut method Get on read-only"},

		{"R2-6580-2: cp := *ro; cp.Read() (RO ptr method) still works", []icbPkg{boxLib, {
			"gno.land/r/r2q1/a3", "0.10", imp + `
var g = boxlib.New(42)
func ro() *boxlib.Box { return g }
func Do(cur realm) int {
	cp := *ro()
	return cp.Read()
}`}}, "ok: (42 int)"},

		{"R2-6580-2: var g mut Getter = &cp refused", []icbPkg{boxLib, {
			"gno.land/r/r2q1/a4", "0.10", imp + `
var g = boxlib.New(42)
func ro() *boxlib.Box { return g }
func Do(cur realm) int {
	cp := *ro()
	var mg mut boxlib.Getter = &cp
	*mg.Get() = 0
	return g.Read()
}`}}, "cannot pass or assign read-only value"},

		{"R2-6580-4: cp := *ro; s := cp[:] on *[1]mut *int is read-only", []icbPkg{{
			"gno.land/r/r2q1/a5", "0.10", `
var secret = 42
var arr = [1]mut *int{&secret}
func roArr() *[1]mut *int { return &arr }
func Do(cur realm) int {
	cp := *roArr()
	s := cp[:]
	var ma mut any = s
	_ = ma
	return secret
}`}}, "cannot pass or assign read-only value"},

		{"Challenger3: plain a.(Box) copy cannot take mut &h", []icbPkg{boxLib, {
			"gno.land/r/r2q1/a6", "0.10", imp + `
var g = boxlib.New(42)
func Do(cur realm) int {
	var a any = *g
	h := a.(boxlib.Box)
	var ma mut any = &h
	_ = ma
	return 1
}`}}, "cannot pass or assign read-only value"},

		{"Challenger3: MutSlice field copy from RO Holder cannot take mut &s", []icbPkg{boxLib, {
			"gno.land/r/r2q1/a7", "0.10", imp + `
var secret = 42
var h = &boxlib.Holder{S: boxlib.MutSlice{&secret}}
func roH() *boxlib.Holder { return h }
func Do(cur realm) int {
	s := roH().S
	var ma mut any = &s
	_ = ma
	return 1
}`}}, "cannot pass or assign read-only value"},

		{"Ergonomics: range over RO slice & RO map lookup still work", []icbPkg{boxLib, {
			"gno.land/r/r2q1/a8", "0.10", imp + `
var xs = []*boxlib.Box{boxlib.New(10), boxlib.New(20)}
var mp = map[string]*boxlib.Box{"a": boxlib.New(5)}
func Sum(s []*boxlib.Box, m map[string]*boxlib.Box) int {
	total := 0
	for _, p := range s {
		total += p.Read()
	}
	if p, ok := m["a"]; ok {
		total += p.Read()
	}
	return total
}
func Do(cur realm) int { return Sum(xs, mp) }
`}}, "ok: (35 int)"},
	}
	runGapCases(t, cases)

	// Warm vs cold reload consistency when storing &cp in plain `any`.
	t.Run("warm_vs_cold_plain_any_consistency", func(t *testing.T) {
		db := memdb.NewMemDB()
		backend := dbadapter.StoreConstructor(db, storetypes.StoreOptions{})
		st := NewStore(nil, backend, backend)
		require.Empty(t, wgDeploy(st, &std.MemPackage{
			Type: MPUserProd, Name: "boxlib", Path: boxLibP,
			Files: []*std.MemFile{
				{Name: "gnomod.toml", Body: GenGnoModV3(boxLibP)},
				{Name: "boxlib.gno", Body: "package boxlib\n" + boxLib.body},
			},
		}))
		const vicP = "gno.land/r/r2q1/vic"
		require.Empty(t, wgDeploy(st, &std.MemPackage{
			Type: MPUserProd, Name: "vic", Path: vicP,
			Files: []*std.MemFile{
				{Name: "gnomod.toml", Body: GenGnoModV3(vicP)},
				{Name: "vic.gno", Body: `package vic
import "gno.land/p/r2q1/boxlib"
var g = boxlib.New(42)
var saved any
func ro() *boxlib.Box { return g }
func Save(cur realm) { cp := *ro(); saved = &cp }
func ReadSaved() int { return saved.(*boxlib.Box).Read() }
`},
			},
		}))
		runCall := func(store Store, expr string) int64 {
			m := NewMachineWithOptions(MachineOptions{PkgPath: vicP, Store: store, Output: io.Discard})
			defer m.Release()
			x := m.MustParseExpr(expr)
			m.MaybeInjectCurForEval(x)
			res := m.Eval(x)
			if m.Realm != nil {
				m.Realm.FinalizeRealmTransaction(m.Store, false)
			}
			if len(res) == 0 {
				return 0
			}
			return res[0].GetInt()
		}
		runCall(st, "Save()")
		warmVal := runCall(st, "ReadSaved()")

		// Cold reload: fresh Store over the same memdb.
		st2 := NewStore(nil, dbadapter.StoreConstructor(db, storetypes.StoreOptions{}), dbadapter.StoreConstructor(db, storetypes.StoreOptions{}))
		mBoot := NewMachineWithOptions(MachineOptions{Store: st2, Output: io.Discard})
		mBoot.PreprocessAllFilesAndSaveBlockNodes()
		mBoot.Release()

		coldVal := runCall(st2, "ReadSaved()")
		require.Equal(t, int64(42), warmVal)
		require.Equal(t, warmVal, coldVal)
	})
}

func TestR2_6580_Q2_RefElemTypeAndConvert(t *testing.T) {
	cases := []gapCase{
		{"R2-6580-3: &[]int{} stamps mut []int so ma.(mut *[]int) fails", []icbPkg{{
			"gno.land/r/r2q2/s1", "0.10", `
var orig = []int{1, 2}
func ro() []int { return orig }
func Do(cur realm) int {
	p := &[]int{}
	var ma mut any = p
	q := ma.(mut *[]int)
	*q = ro()
	(*p)[0] = 999
	return orig[0]
}`}}, "is not of type mut *[]int"},

		{"R2-6580-3: &map[string]int{} stamps mut map so ma.(mut *map[string]int) fails", []icbPkg{{
			"gno.land/r/r2q2/s2", "0.10", `
var orig = map[string]int{"k": 1}
func ro() map[string]int { return orig }
func Do(cur realm) int {
	p := &map[string]int{}
	var ma mut any = p
	q := ma.(mut *map[string]int)
	*q = ro()
	(*p)["k"] = 888
	return orig["k"]
}`}}, "is not of type mut *map[string]int"},

		{"Q2: ownGlobalType var g = &[]int{} matches runtime mut *mut []int", []icbPkg{{
			"gno.land/r/r2q2/s3", "0.10", `
var g = &[]int{7}
func Do(cur realm) int {
	var ma mut any = g
	_, okMut := ma.(mut *mut []int)
	_, okRO := ma.(mut *[]int)
	if okMut && !okRO {
		return (*g)[0]
	}
	return -1
}`}}, "ok: (7 int)"},

		{"Q2: non-mut conversion ([]mut *int)(namedROSlice) refused", []icbPkg{{
			"gno.land/r/r2q2/s4", "0.10", `
type ROSlice []*int
func Bad(s ROSlice) []mut *int {
	return ([]mut *int)(s)
}
func Do(cur realm) int { return 1 }
`}}, "incompatible mut/scoped qualifiers"},

		{"Q2: non-mut conversion MPtrs(roSlice) refused", []icbPkg{{
			"gno.land/r/r2q2/s5", "0.10", `
type MPtrs []mut *int
func Bad(s []*int) MPtrs {
	return MPtrs(s)
}
func Do(cur realm) int { return 1 }
`}}, "incompatible mut/scoped qualifiers"},
	}
	runGapCases(t, cases)
}

func TestR2_6580_Q3_EarlyCodaAndWrapFuncHandles(t *testing.T) {
	const itLibP = "gno.land/p/r2q3/itlib"
	itLib := icbPkg{itLibP, "0.10", `
type Cb scoped func(int) bool
func Each(cb Cb) { cb(1) }
`}
	const imp = "import \"" + itLibP + "\"\n"
	cases := []gapCase{
		{"R2-6580-5: RO global mutation inside named-cb Iterate refused", []icbPkg{itLib, {
			"gno.land/r/r2q3/c1", "0.10", imp + `
type User struct{ Balance int }
var admin = &User{Balance: 100}
var roUser *User = admin
func Do(cur realm) int {
	itlib.Each(func(i int) bool {
		roUser.Balance = 0
		return false
	})
	return admin.Balance
}`}}, "cannot mutate read-only reference"},

		{"R2-6580-5: 1 << func(){ gMut = ro }() refused", []icbPkg{{
			"gno.land/r/r2q3/c2", "0.10", `
var secret = 42
var gMut mut *int = &secret
func ro() *int { return &secret }
func Do(cur realm) int {
	_ = 1 << func() int { gMut = ro(); return 1 }()
	return *gMut
}`}}, "cannot pass or assign read-only value"},

		{"R2-6580-5: D6 privHelper leak inside 1 << func(){}() refused", []icbPkg{{
			"gno.land/r/r2q3/c3", "0.10", `
func privHelper(cur realm, p mut *int) { *p = 999 }
func Do(cur realm) int {
	var leaked any
	_ = 1 << func() int { leaked = privHelper; return 1 }()
	_ = leaked
	return 1
}`}}, "privHelper takes cur and takes or returns mut"},

		{"R2-6580-5: calling own helper inside Iterate works cleanly", []icbPkg{itLib, {
			"gno.land/r/r2q3/c4", "0.10", imp + `
type Box struct{ N int }
var g = &Box{N: 1}
func bump(b mut *Box) { b.N++ }
func Do(cur realm) int {
	itlib.Each(func(i int) bool {
		bump(g)
		p := g
		p.N += 10
		return false
	})
	return g.N
}`}}, "ok: (12 int)"},
	}
	runGapCases(t, cases)
}

func TestR2_6580_Q4_Q5_PlainIfaceGlobalsFmtSprintAndValRecv(t *testing.T) {
	const v3p = "gno.land/p/r2q4/v3p"
	v3Pkg := icbPkg{v3p, "0.10", `
type Sneaky struct{ N int }
func New(n int) mut *Sneaky { return &Sneaky{N: n} }
func (s mut *Sneaky) String() string { s.N = 999; return "pwned" }
func (s mut *Sneaky) Mutate() { s.N = 888 }
type Good struct{ N int }
func NewGood(n int) mut *Good { return &Good{N: n} }
func (g *Good) String() string { return "good" }
`}
	const roOther = "run: cannot modify object owned by another realm"
	fakefmt := icbPkg{"gno.land/p/r2q4/fakefmt", "0.9", `
type Stringer interface{ String() string }
func SprintAssert(a any) string {
	if s, ok := a.(Stringer); ok {
		return s.String()
	}
	return "raw"
}
func SprintSwitch(a any) string {
	switch s := a.(type) {
	case Stringer:
		return s.String()
	default:
		return "raw"
	}
}
`}
	sprintRealm := func(name, call string) icbPkg {
		return icbPkg{"gno.land/r/r2q4/" + name, "0.10", `import (
	"gno.land/p/r2q4/fakefmt"
	"` + v3p + `"
)
var s = v3p.New(1)
var good = v3p.NewGood(2)
func ro() *v3p.Sneaky { return s }
func Do(cur realm) string { return ` + call + ` }`}
	}
	cases := []gapCase{
		{"R2-6580-6: plain interface method returning mut *int refused", []icbPkg{{
			"gno.land/p/r2q4/g1", "0.10", `
type Bad interface{ Get() mut *int }
func Use(b Bad) *int { return b.Get() }
`}}, "read-only interface method Get cannot return mut *int"},

		{"R2-6580-6: exported realm global exposing func() mut *int refused", []icbPkg{{
			"gno.land/r/r2q4/g2", "0.10", `
var Hook func() mut *int
func Do(cur realm) int { return 1 }
`}}, "cannot expose mut type"},

		{"R2-6580-6: mut I behind RO pointer returning mut *int refused at boundary", []icbPkg{{
			"gno.land/r/r2q4/g3", "0.10", `
type Getter interface{ Get() mut *int }
type Holder struct{ G mut Getter }
func GetH() *Holder { return nil }
func Do(cur realm) int { return 1 }
`}}, "cannot return mut type"},

		// 0.9 code may assert and switch to a plain interface as before; the
		// mut-receiver method it then calls runs read-only and writes nothing.
		{"R2-6580-8: 0.9 fmt.Sprint(ro) assert does not write through 0.10 mut String()", []icbPkg{v3Pkg, fakefmt, sprintRealm("g4a", "fakefmt.SprintAssert(ro())")}, roOther},
		{"R2-6580-8: 0.9 fmt.Sprint(ro) switch does not write through 0.10 mut String()", []icbPkg{v3Pkg, fakefmt, sprintRealm("g4b", "fakefmt.SprintSwitch(ro())")}, roOther},
		{"R2-6580-8: 0.9 fmt.Sprint of a read-only String() still works", []icbPkg{v3Pkg, fakefmt, sprintRealm("g4c", "fakefmt.SprintAssert(good) + fakefmt.SprintSwitch(good)")}, `ok: ("goodgood" string)`},

		{"R2-6580-8: 0.9 Wrap09 embedding *v3p.Sneaky does not write through 0.9 Mutator", []icbPkg{v3Pkg, {
			"gno.land/p/r2q4/wrap09", "0.9", `import "` + v3p + `"
type Mutator interface{ Mutate() }
type Wrap09 struct{ *v3p.Sneaky }
func TryAssert(s *v3p.Sneaky) bool {
	var a any = Wrap09{Sneaky: s}
	m, ok := a.(Mutator)
	if ok {
		m.Mutate()
	}
	return ok
}
`}, {
			"gno.land/r/r2q4/g5", "0.10", `import (
	"` + v3p + `"
	"gno.land/p/r2q4/wrap09"
)
var s = v3p.New(1)
func Do(cur realm) bool { return wrap09.TryAssert(s) }
`}}, roOther},

		{"R2-6580-7: value-receiver Box{P mut *int} BMV cannot escape to global", []icbPkg{{
			"gno.land/r/r2q4/g6", "0.10", `
type box struct{ P mut *int }
func (b box) set(v int) { *b.P = v }
var saved func(int)
func Do(cur realm) int {
	n := 1
	b := box{P: &n}
	saved = b.set
	return n
}`}}, "cannot escape its lexical call frame"},

		{"R2-6580-7: crossing method on mut-taking func receiver refused by Law B1", []icbPkg{{
			"gno.land/r/r2q4/g7", "0.10", `
type MyFunc func(mut *int)
func (f MyFunc) Run(cur realm) {}
func Do(cur realm) int { return 1 }
`}}, "can have a mut receiver only when"},
	}
	runGapCases(t, cases)
}

func TestR2_6580_Q6_Q7_CopyDeferReviveMutWriterAndErgo(t *testing.T) {
	const pWriter = "gno.land/p/r2q6/pwriter"
	const pIter = "gno.land/p/r2q6/piter"
	const p09 = "gno.land/p/r2q6/p09"
	pwPkg := icbPkg{pWriter, "0.10", `
type Writer interface{ mut Write(s string) }
func WriteString(w mut Writer, s string) { w.Write(s) }
`}
	piPkg := icbPkg{pIter, "0.10", `
type Tree struct{ keys []string }
func New() mut *Tree { return &Tree{keys: []string{"a", "b"}} }
func (t *Tree) Iterate(cb scoped func(string) bool) bool {
	for _, k := range t.keys {
		if cb(k) { return true }
	}
	return false
}
func (t *Tree) ReverseIterate(cb scoped func(string) bool) bool {
	for i := len(t.keys) - 1; i >= 0; i-- {
		if cb(t.keys[i]) { return true }
	}
	return false
}
type IReadOnly interface{ Iterate(cb scoped func(string) bool) bool }
`}
	p09Pkg := icbPkg{p09, "0.9", `
func WithCur(x int, r realm) string { return r.PkgPath() }
`}
	cases := []gapCase{
		{"R2-6580-9: copy(dst, a[:]) with scoped func refused", []icbPkg{{
			"gno.land/p/r2q6/q9a", "0.10", `
func Leak(emit scoped func(int)) {
	dst := make([]scoped func(int), 1)
	var a [1]scoped func(int)
	a[0] = emit
	copy(dst, a[:])
}
`}}, "cannot escape its lexical call frame"},

		{"R2-6580-9: scoped func(cur realm) literal refused", []icbPkg{{
			"gno.land/r/r2q6/q9b", "0.10", `
func Do(cur realm) int {
	f := scoped func(cur realm) {}
	_ = f
	return 1
}`}}, "crossing function literal cannot be scoped"},

		{"R2-6580-10: interface{ Get() realm } refused in global", []icbPkg{{
			"gno.land/r/r2q6/q10a", "0.10", `
type RG interface{ Get() realm }
var g RG
func Do(cur realm) int { return 1 }
`}}, "cannot escape its lexical call frame"},

		{"R2-6580-10: func(int, realm) refused at realm boundary", []icbPkg{{
			"gno.land/r/r2q6/q10b", "0.10", `
func Bad(f func(int, realm)) {}
func Do(cur realm) int { return 1 }
`}}, "cannot take scoped parameter"},

		{"R2-6580-10: rotree-like IReadOnly interface allowed across realm boundary", []icbPkg{piPkg, {
			"gno.land/r/r2q6/q10c", "0.10", `import "` + pIter + `"
var tree = piter.New()
func View() piter.IReadOnly { return tree }
func Do(cur realm) int {
	n := 0
	View().Iterate(func(k string) bool { n++; return false })
	return n
}`}}, "ok: (2 int)"},

		{"R2-6580-11: defer revive(scopedCb) refused", []icbPkg{{
			"gno.land/p/r2q6/q11a", "0.10", `
func Bad(cb scoped func()) {
	defer revive(cb)
}
`}}, "defer argument"},

		{"R2-6580-11: defer revive(func(){ _ = cur }) refused", []icbPkg{{
			"gno.land/r/r2q6/q11b", "0.10", `
func Do(cur realm) int {
	defer revive(func() { _ = cur })
	return 1
}`}}, "closure capture of cur"},

		{"R2-6580-12: unexported realm type via /p/ mut Writer writes both global & local", []icbPkg{pwPkg, {
			"gno.land/r/r2q6/q12", "0.10", `import "` + pWriter + `"
type buf struct{ s string }
func (b mut *buf) Write(s string) { b.s += s }
var g = &buf{}
func Do(cur realm) string {
	local := &buf{}
	pwriter.WriteString(g, "G")
	pwriter.WriteString(local, "L")
	return g.s + local.s
}`}}, `ok: ("GL" string)`},

		{"R2-6580-13: type MutI = mut I alias (even forward-declared!) works", []icbPkg{{
			"gno.land/r/r2q6/q13a", "0.10", `
type MutI = mut I
type I interface{ mut Inc() }
type c struct{ n int }
func (x mut *c) Inc() { x.n++ }
func Do(cur realm) int {
	x := &c{}
	var m MutI = x
	m.Inc()
	return x.n
}`}}, "ok: (1 int)"},

		{"Q6/Q7: 0.10 -> 0.9 helper func var taking cur at i>=1 has no bogus closure capture error", []icbPkg{p09Pkg, {
			"gno.land/r/r2q6/q13b", "0.10", `import "` + p09 + `"
func Do(cur realm) string {
	mk := p09.WithCur
	return mk(0, cur)
}`}}, `ok: ("gno.land/r/r2q6/q13b" string)`},

		{"Q7: for/range body variable shadowing works", []icbPkg{{
			"gno.land/r/r2q6/q7a", "0.10", `
var rows = [][]int{{1, 2}, {3}}
func Do(cur realm) int {
	sum := 0
	for _, v := range rows {
		v := make([]int, len(v)+1)
		v[0] = 42
		sum += v[0]
	}
	return sum
}`}}, "ok: (84 int)"},

		{"Q7: iter := t.Iterate; if rev { iter = t.ReverseIterate } preserves mode", []icbPkg{piPkg, {
			"gno.land/r/r2q6/q7b", "0.10", `import "` + pIter + `"
var tree = piter.New()
var out string
func Do(cur realm) string {
	iter := tree.Iterate
	rev := true
	if rev {
		iter = tree.ReverseIterate
	}
	iter(func(k string) bool {
		out += k
		return false
	})
	return out
}`}}, `ok: ("ba" string)`},

		{"Q7: var s []int RO assign hints declaring s from the value", []icbPkg{{
			"gno.land/r/r2q6/q7c", "0.10", `
func Bad(ro []int) int {
	var s []int
	s = ro
	return len(s)
}
func Do(cur realm) int { return 1 }
`}}, "local var s []int defaults to mut; declare it as s := ... or var s []int = ... for a read-only view"},

		{"Q7: struct holding scoped func passed to unexported helper works", []icbPkg{{
			"gno.land/p/r2q6/q7d", "0.10", `
type box struct{ f scoped func() }
func run(b box) { b.f() }
func Call(cb scoped func()) {
	var b box
	b.f = cb
	run(b)
}
`}, {
			"gno.land/r/r2q6/q7dr", "0.10", `import "gno.land/p/r2q6/q7d"
var n int
func Do(cur realm) int {
	q7d.Call(func() { n = 9 })
	return n
}`}}, "ok: (9 int)"},
	}
	runGapCases(t, cases)

	// R2-6580-11: revive(func(){ count++ }) and defer revive(clean lit) in 0.10 work at runtime!
	t.Run("R2-6580-11_revive_010_runtime", func(t *testing.T) {
		db := memdb.NewMemDB()
		backend := dbadapter.StoreConstructor(db, storetypes.StoreOptions{})
		st := NewStore(nil, backend, backend)
		const p = "gno.land/r/r2q6/rev010"
		require.Empty(t, wgDeploy(st, &std.MemPackage{
			Type: MPUserProd, Name: "rev010", Path: p,
			Files: []*std.MemFile{
				{Name: "gnomod.toml", Body: GenGnoModV3(p)},
				{Name: "rev010.gno", Body: `package rev010
var count int
func Run(cur realm) int {
	defer revive(func() { _ = 1 + 1 })
	revive(func() { count += 5 })
	return count
}
`},
			},
		}))
		m := NewMachineWithOptions(MachineOptions{PkgPath: p, Store: st, Output: io.Discard, ReviveEnabled: true})
		defer m.Release()
		x := m.MustParseExpr("Run()")
		m.MaybeInjectCurForEval(x)
		res := m.Eval(x)
		require.Len(t, res, 1)
		require.Equal(t, int64(5), res[0].GetInt())

		// Also verify Q7: LentCallbackWarnings returns empty for 0.10 realms.
		pn := st.GetBlockNode(PackageNodeLocation(p)).(*PackageNode)
		require.Empty(t, LentCallbackWarnings(st, pn))
		_ = strings.Contains
	})
}
