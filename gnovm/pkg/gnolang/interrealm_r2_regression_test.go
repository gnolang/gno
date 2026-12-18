package gnolang

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

type r2Env struct {
	t       *testing.T
	db      *memdb.MemDB
	store   Store
	pkgs    map[string]*std.MemPackage
	imports map[string]string
	seq     int
}

func newR2Env(t *testing.T) *r2Env {
	t.Helper()
	db := memdb.NewMemDB()
	backend := dbadapter.StoreConstructor(db, storetypes.StoreOptions{})
	store := NewStore(nil, backend, backend)
	return &r2Env{
		t:       t,
		db:      db,
		store:   store,
		pkgs:    map[string]*std.MemPackage{},
		imports: map[string]string{},
	}
}

func (e *r2Env) deploy(pkgPath, name, body string) {
	e.t.Helper()
	mp := &std.MemPackage{
		Type: MPUserProd, Name: name, Path: pkgPath,
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: "module = \"" + pkgPath + "\"\ngno = \"0.9\"\n"},
			{Name: name + ".gno", Body: "package " + name + "\n\n" + body + "\n"},
		},
	}
	e.pkgs[pkgPath] = mp
	m := NewMachineWithOptions(MachineOptions{
		Store:  e.store,
		Output: io.Discard,
	})
	defer m.Release()
	m.RunMemPackage(mp, true)
	e.store.AddMemPackage(mp, MPUserProd)
}

func (e *r2Env) coldReload() {
	e.t.Helper()
	backend := dbadapter.StoreConstructor(e.db, storetypes.StoreOptions{})
	e.store = NewStore(nil, backend, backend)
	m := NewMachineWithOptions(MachineOptions{Store: e.store, Output: io.Discard})
	defer m.Release()
	m.PreprocessAllFilesAndSaveBlockNodes()
}

func (e *r2Env) eval(pkgPath, fnName string) (res []TypedValue, panicVal any) {
	e.t.Helper()
	m := NewMachineWithOptions(MachineOptions{
		PkgPath: pkgPath,
		Store:   e.store,
		Output:  io.Discard,
	})
	defer m.Release()
	defer func() {
		if r := recover(); r != nil {
			panicVal = r
		}
	}()
	res = m.Eval(Call(X(fnName)))
	if m.Realm != nil {
		m.Realm.FinalizeRealmTransaction(m.Store, false)
	}
	return res, nil
}

func (e *r2Env) drive(imports []string, body string) (panicVal any) {
	e.t.Helper()
	e.seq++
	m := NewMachineWithOptions(MachineOptions{
		Store:         e.store,
		Output:        io.Discard,
		ReviveEnabled: true,
	})
	defer m.Release()
	defer func() {
		if r := recover(); r != nil {
			panicVal = r
		}
	}()
	var impLines []string
	for _, imp := range imports {
		impLines = append(impLines, "\t\""+imp+"\"")
	}
	impBlock := ""
	if len(impLines) > 0 {
		impBlock = "import (\n" + strings.Join(impLines, "\n") + "\n)\n"
	}
	pkgName := fmt.Sprintf("drv%d", e.seq)
	mp := &std.MemPackage{
		Type: MPUserProd, Name: pkgName, Path: "gno.land/r/r2drv/" + pkgName,
		Files: []*std.MemFile{{Name: pkgName + ".gno", Body: "package " + pkgName + "\n" + impBlock + "func main(cur realm) {\n" + body + "\n}\n"}},
	}
	m.RunMemPackage(mp, false)
	m.RunMainMaybeCrossing()
	if m.Realm != nil {
		m.Realm.FinalizeRealmTransaction(m.Store, false)
	}
	return nil
}

func TestR2_6495_P1_DeferCrossAndSubTokenCur(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/r/r2p1/victim", "victim", `
type Box struct{ N int }

var b = &Box{N: 1}

func Get() int { return b.N }

func Bump(cur realm) { b.N++ }

func (x *Box) BumpMethod(cur realm) { x.N++ }

func OwnMethodExpr(cur realm) {
	(*Box).BumpMethod(b, cur)
}

func OwnMethodExprValue(cur realm) {
	f := (*Box).BumpMethod
	f(b, cur)
}

func DeferSelf(cur realm) {
	defer Bump(cur)
}

func SubTokenMethodExprVal(cur realm) {
	f := (*Box).BumpMethod
	f(b, cur.Sub("child"))
}

func NilRealmMethodExprVal(cur realm) {
	f := (*Box).BumpMethod
	f(b, nil)
}

func NonCrossingMethodExprVal() {
	f := (*Box).BumpMethod
	f(b, nil)
}
`)
	e.deploy("gno.land/r/r2p1/caller", "caller", `
import "gno.land/r/r2p1/victim"

var own int

func DeferCrossClosure(cur realm) {
	own++
	defer func() { victim.Bump(cross(cur)) }()
}

func RunOwnMethodExpr(cur realm)         { victim.OwnMethodExpr(cross(cur)) }
func RunOwnMethodExprValue(cur realm)    { victim.OwnMethodExprValue(cross(cur)) }
func RunDeferSelf(cur realm)             { victim.DeferSelf(cross(cur)) }
func RunSubTokenMethodExprVal(cur realm) { victim.SubTokenMethodExprVal(cross(cur)) }
func RunNilRealmMethodExprVal(cur realm) { victim.NilRealmMethodExprVal(cross(cur)) }
func RunNonCrossingMethodExprVal()       { victim.NonCrossingMethodExprVal() }
func GetOwn() int                        { return own }
`)

	drive := func(body string) any {
		return e.drive([]string{"gno.land/r/r2p1/caller"}, body)
	}

	// Deferred closure crossing call into victim must enter victim's realm and commit.
	require.Nil(t, drive("caller.DeferCrossClosure(cross(cur))"))
	res, p := e.eval("gno.land/r/r2p1/victim", "Get")
	require.Nil(t, p)
	require.Equal(t, int64(2), res[0].GetInt())

	// Direct defer of cross(cur) is refused at preprocess.
	require.Panics(t, func() {
		e.deploy("gno.land/r/r2p1/baddefer", "baddefer", `
import "gno.land/r/r2p1/victim"
func Bad(cur realm) { defer victim.Bump(cross(cur)) }
`)
	})

	// Direct own crossing method expression and stored method expression value work.
	require.Nil(t, drive("caller.RunOwnMethodExpr(cross(cur))"))
	require.Nil(t, drive("caller.RunOwnMethodExprValue(cross(cur))"))
	require.Nil(t, drive("caller.RunDeferSelf(cross(cur))"))
	res, p = e.eval("gno.land/r/r2p1/victim", "Get")
	require.Nil(t, p)
	require.Equal(t, int64(5), res[0].GetInt())

	// Sub-token cur, nil realm, or non-crossing caller via crossing method expression must panic.
	p = drive("caller.RunSubTokenMethodExprVal(cross(cur))")
	require.NotNil(t, p, "sub-token cur on crossing method expr value must be rejected")
	p = drive("caller.RunNilRealmMethodExprVal(cross(cur))")
	require.NotNil(t, p, "nil realm on crossing method expr value must be rejected")
	p = drive("caller.RunNonCrossingMethodExprVal()")
	require.NotNil(t, p, "non-crossing caller invoking crossing method expr value must be rejected")

	// Cross-realm direct crossing method expression must be refused at preprocess.
	require.Panics(t, func() {
		e.deploy("gno.land/r/r2p1/badmeth", "badmeth", `
import "gno.land/r/r2p1/victim"

func Bad(cur realm, b *victim.Box) {
	(*victim.Box).BumpMethod(b, cur)
}
`)
	})

	// Own direct crossing method expression with non-cur arg refused at preprocess.
	require.Panics(t, func() {
		e.deploy("gno.land/r/r2p1/badsub", "badsub", `
type S struct{}
func (s *S) M(cur realm) {}
func Bad(cur realm, s *S) {
	sub := cur.Sub("x")
	(*S).M(s, sub)
}
`)
	})
}

func TestR2_6495_P2_P3_P4_PersistedBMVAndCrossStretchAndCycle(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/r2p2/box", "box", `
type Box struct{ N int }

func New(n int) *Box { return &Box{N: n} }
func (b *Box) Set(n int) { b.N = n }
func (b *Box) Inc() { b.N++ }
func (b *Box) Get() int { return b.N }
`)
	e.deploy("gno.land/r/r2p2/victim", "victim", `
import "gno.land/p/r2p2/box"

var (
	secret   = box.New(10)
	savedSet func(int)
	rawBytes = []byte("hello")
	intVal   = 42
)

func init() {
	savedSet = secret.Set
}

func Secret() *box.Box     { return secret }
func SecretVal() int       { return secret.Get() }
func SavedSetter() func(int) { return savedSet }
func RawBytes() []byte     { return rawBytes }
func IntPtr() *int         { return &intVal }
func IntVal() int          { return intVal }

// CallSaved invokes a persisted BMV bound in init() from inside victim's own crossing call.
func CallSaved(cur realm) {
	savedSet(99)
}

// MakeROBMV binds a BMV in a non-crossing (startReadOnly) stretch and returns it.
func MakeROBMV() func(int) {
	return secret.Set
}

// UseROBMVInNewRO runs in a NEW startReadOnly stretch (non-crossing) and calls a BMV
// bound in an earlier stretch — must run startView, not borrow this stretch's scratch.
func UseROBMVInNewRO(fn func(int)) {
	fn(77)
}

// SameStretchScratch tests that a heap-captured local allocated inside startReadOnly
// propagates scratch to its HeapItemValue and remains writable in the same stretch.
func SameStretchScratch() int {
	b := box.New(5)
	inc := func() { b.Inc() }
	inc()
	return b.Get()
}

// CyclicPointerCheck tests that unstoredWrite terminates on cyclic pointer types.
type P *P
func CyclicPointerCheck() int {
	var p P
	p = &p
	_ = p
	return 1
}

// ViewStringConv tests string([]byte) conversion on a readonly slice.
func ViewStringConv(b []byte) string {
	return string(b)
}
`)

	drive := func(body string) any {
		return e.drive([]string{"gno.land/r/r2p2/victim"}, body)
	}

	// 1. Persisted BMV cannot write persisted state on warm store.
	require.NotNil(t, drive("victim.CallSaved(cross(cur))"), "persisted BMV must not write (warm)")
	res, p := e.eval("gno.land/r/r2p2/victim", "SecretVal")
	require.Nil(t, p)
	require.Equal(t, int64(10), res[0].GetInt())

	// 2. Same after cold reload (fresh Store over same memdb).
	e.coldReload()
	require.NotNil(t, drive("victim.CallSaved(cross(cur))"), "persisted BMV must not write (cold)")
	res, p = e.eval("gno.land/r/r2p2/victim", "SecretVal")
	require.Nil(t, p)
	require.Equal(t, int64(10), res[0].GetInt())

	// 3. Pointer dereference write `*p = 99` on persisted *int must panic.
	require.NotNil(t, drive("p := victim.IntPtr(); *p = 99"), "*p write on persisted realm pointer must panic")
	res, p = e.eval("gno.land/r/r2p2/victim", "IntVal")
	require.Nil(t, p)
	require.Equal(t, int64(42), res[0].GetInt())

	// 4. Cross-stretch RO BMV (bound in stretch S1, called in stretch S2) must panic.
	require.NotNil(t, drive("fn := victim.MakeROBMV(); victim.UseROBMVInNewRO(fn)"))
	res, p = e.eval("gno.land/r/r2p2/victim", "SecretVal")
	require.Nil(t, p)
	require.Equal(t, int64(10), res[0].GetInt())

	// 5. Same-stretch heap-captured local works cleanly in startReadOnly.
	require.Nil(t, drive("if victim.SameStretchScratch() != 6 { panic(\"bad\") }"))

	// 6. Cyclic pointer type in startReadOnly terminates without stack overflow.
	require.Nil(t, drive("if victim.CyclicPointerCheck() != 1 { panic(\"bad\") }"))

	// 7. string([]byte) on foreign readonly slice succeeds without mutating.
	require.Nil(t, drive(`if victim.ViewStringConv(victim.RawBytes()) != "hello" { panic("bad") }`))
}

func TestR2_6495_P6_TwoHopR2cAndLibMemoNoPoison(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/r2p6/leaf", "leaf", `
type Sink interface{ Write(int) }

func RunOn(s Sink, n int) { s.Write(n) }
`)
	e.deploy("gno.land/p/r2p6/mid", "mid", `
import "gno.land/p/r2p6/leaf"

type Holder struct{ V int }

func (h *Holder) Write(n int) { h.V = n }

// CallLeaf is a legitimate 2-hop chain: realm -> mid -> leaf -> Holder.Write.
func CallLeaf(h *Holder, n int) {
	leaf.RunOn(h, n)
}

// CallAny runs a caller-supplied callback against h.
func CallAny(h *Holder, cb func(*Holder)) {
	cb(h)
}
`)
	e.deploy("gno.land/p/r2p6/evil", "evil", `
import "gno.land/p/r2p6/mid"

func Corrupt(h *mid.Holder) { h.V = 666 }
`)
	e.deploy("gno.land/r/r2p6/victim", "victim", `
import "gno.land/p/r2p6/mid"

var h = &mid.Holder{V: 1}

func Val() int { return h.V }

// Good exercises 2-hop trusted chain (victim imports mid, mid imports leaf).
func Good(cur realm, n int) {
	mid.CallLeaf(h, n)
}

// RunUntrusted invokes a caller-supplied /p/ callback via mid; must NOT mutate h
// even after Good warmed libMemo.
func RunUntrusted(cur realm, cb func(*mid.Holder)) {
	mid.CallAny(h, cb)
}
`)

	drive := func(body string) any {
		return e.drive([]string{"gno.land/p/r2p6/evil", "gno.land/r/r2p6/victim"}, body)
	}

	// Legitimate 2-hop call succeeds and warms libMemo.
	require.Nil(t, drive("victim.Good(cross(cur), 7)"))
	res, p := e.eval("gno.land/r/r2p6/victim", "Val")
	require.Nil(t, p)
	require.Equal(t, int64(7), res[0].GetInt())

	// Attacker-supplied /p/ callback (not imported by victim or mid) must be blocked!
	require.NotNil(t, drive("victim.RunUntrusted(cross(cur), evil.Corrupt)"))
	res, p = e.eval("gno.land/r/r2p6/victim", "Val")
	require.Nil(t, p)
	require.Equal(t, int64(7), res[0].GetInt())
}

func TestR2_6495_P7_ReviveCommaOkNestedConvAndLint(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/r2p7/lib", "lib", `
type H1 func()
type H2 func()

func CallAny(cb any) {
	if fn, ok := cb.(func()); ok {
		fn()
	}
}

func CallH1(h H1) { h() }
`)
	e.deploy("gno.land/r/r2p7/app", "app", `
import "gno.land/p/r2p7/lib"

var count int

func Count() int { return count }

func TestRevive(cur realm) {
	revive(func() { count++ })
}

func TestCommaOk(cur realm) {
	lib.CallAny(func() { count++ })
}

func TestNestedConv(cur realm) {
	lib.CallH1(lib.H1(lib.H2(func() { count++ })))
}
`)

	drive := func(body string) any {
		return e.drive([]string{"gno.land/r/r2p7/app"}, body)
	}

	require.Nil(t, drive("app.TestRevive(cross(cur))"))
	require.Nil(t, drive("app.TestCommaOk(cross(cur))"))
	require.Nil(t, drive("app.TestNestedConv(cross(cur))"))
	res, p := e.eval("gno.land/r/r2p7/app", "Count")
	require.Nil(t, p)
	require.Equal(t, int64(3), res[0].GetInt())
}

func TestR2_6495_P7_RealmValueAndTestPkgGate(t *testing.T) {
	victim := &std.MemPackage{
		Type: MPUserProd, Name: "victim", Path: "gno.land/r/r2v/victim",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: "module = \"gno.land/r/r2v/victim\"\ngno = \"0.9\"\n"},
			{Name: "v.gno", Body: `package victim

type S struct{ N int }
type TakeFn func(S)
type Raw struct{ s int }

var Arr [2]S

func GetPtr() *S { return &Arr[0] }
func Pair() (int, S) { return 0, S{} }
func Take(S) {}
func Take2(int, S) {}
func GetTake() TakeFn { return Take }
func Hidden() struct{ n int } { return struct{ n int }{1} }
`},
		},
	}
	opts := TypeCheckOptions{Getter: mockPackageGetter{victim}, Mode: TCLatestStrict}

	cases := []struct {
		name string
		body string
	}{
		{"named func call", "import \"gno.land/r/r2v/victim\"\nfunc F() { victim.GetTake()(struct{ N int }{}) }"},
		{"multi-return forward", "import \"gno.land/r/r2v/victim\"\nfunc F() { victim.Take2(victim.Pair()) }"},
		{"unnamed unexported field", "import \"gno.land/r/r2v/victim\"\nfunc F() { var x any = victim.Hidden(); _ = x }"},
		{"range assign into any", "import \"gno.land/r/r2v/victim\"\nfunc F() { var x any; for _, x = range victim.Arr { _ = x } }"},
		{"blank var decl", "import \"gno.land/r/r2v/victim\"\nvar _ victim.S"},
		{"addr of composite lit", "import \"gno.land/r/r2v/victim\"\nfunc F() { p := &victim.S{}; _ = p }"},
		{"new foreign", "import \"gno.land/r/r2v/victim\"\nfunc F() { p := new(victim.S); _ = p }"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := TypeCheckMemPackage(probePkg(tc.body), opts)
			require.Error(t, err, "expected deploy-time refusal for %s", tc.name)
			require.Contains(t, err.Error(), "outside its realm")
		})
	}

	// External _test package must also enforce checkRealmValues + checkLitRealmResults.
	t.Run("external _test package", func(t *testing.T) {
		mp := &std.MemPackage{
			Type: MPUserAll, Name: "probe", Path: "gno.land/r/r2v/probe",
			Files: []*std.MemFile{
				{Name: "gnomod.toml", Body: "module = \"gno.land/r/r2v/probe\"\ngno = \"0.9\"\n"},
				{Name: "probe.gno", Body: "package probe\nfunc Ok() {}\n"},
				{Name: "probe_test.gno", Body: "package probe_test\nimport \"gno.land/r/r2v/victim\"\nvar _ victim.S\n"},
			},
		}
		_, err := TypeCheckMemPackage(mp, opts)
		require.Error(t, err)
		require.Contains(t, err.Error(), "outside its realm")
	})

	t.Run("external _test lit realm result", func(t *testing.T) {
		mp := &std.MemPackage{
			Type: MPUserAll, Name: "probe2", Path: "gno.land/r/r2v/probe2",
			Files: []*std.MemFile{
				{Name: "gnomod.toml", Body: "module = \"gno.land/r/r2v/probe2\"\ngno = \"0.9\"\n"},
				{Name: "probe2.gno", Body: "package probe2\nfunc Ok() {}\n"},
				{Name: "probe2_test.gno", Body: "package probe2_test\nfunc F(cur realm) { g := func() realm { return cur }; _ = g }\n"},
			},
		}
		_, err := TypeCheckMemPackage(mp, opts)
		require.Error(t, err)
		require.Contains(t, err.Error(), "result cannot hold a realm value")
	})
}

func TestR2_6495_P2_StartViewBMVCannotForge(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/r2sv/box", "box", `
type Box struct{ N int }
func New(n int) *Box { return &Box{N: n} }
func (b *Box) Set(n int) { b.N = n }
func (b *Box) Get() int { return b.N }
func MakeBMV(b *Box) func(int) { return b.Set }
`)
	e.deploy("gno.land/r/r2sv/victim", "victim", `
import "gno.land/p/r2sv/box"

var target = box.New(1)
func Target() *box.Box { return target }
func Val() int { return target.Get() }

// RunCallback invokes cb inside victim's own crossing call.
func RunCallback(cur realm, cb func(int)) {
	cb(99)
}

// RunInView invokes f in startView via an untrusted /p/ closure and returns its result.
func RunUntrusted(f func() func(int)) func(int) {
	return f()
}
`)
	e.deploy("gno.land/p/r2sv/untrusted", "untrusted", `
import "gno.land/p/r2sv/box"

// BindInView runs inside startView (not imported by victim) and returns b.Set.
func BindInView(b *box.Box) func() func(int) {
	return func() func(int) {
		return b.Set
	}
}
`)
	// Bind b.Set inside pure startView (stamps viewOnlyPkgID), then pass it back into victim's crossing call.
	p := e.drive([]string{"gno.land/p/r2sv/untrusted", "gno.land/r/r2sv/victim"}, `
	bmv := victim.RunUntrusted(untrusted.BindInView(victim.Target()))
	victim.RunCallback(cross(cur), bmv)
`)
	require.NotNil(t, p, "BMV bound in startView must not gain binder authority in victim")
	res, errP := e.eval("gno.land/r/r2sv/victim", "Val")
	require.Nil(t, errP)
	require.Equal(t, int64(1), res[0].GetInt())
}

func TestR2_6495_P7_LendLint(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/r2ll/lib", "lib", `
type H1 func()
type H2 func()

type Hub struct{ fns []func() }
var GlobalHub = &Hub{}
func (h *Hub) Add(f func()) { h.fns = append(h.fns, f) }
func CallH1(h H1) { h() }
`)
	e.deploy("gno.land/r/r2ll/app", "app", `
import "gno.land/p/r2ll/lib"

var (
	count int
	hooks = map[string]func(){}
)

func BadPkgGlobalRecv(cur realm) {
	lib.GlobalHub.Add(func() { count++ })
}

func BadRefAlias(cur realm) {
	m := hooks
	m["k"] = func() { count++ }
}

func GoodNestedConv(cur realm) {
	lib.CallH1(lib.H1(lib.H2(func() { count++ })))
}

func GoodRevive(cur realm) {
	revive(func() { count++ })
}
`)
	pn := e.store.GetBlockNode(PackageNodeLocation("gno.land/r/r2ll/app")).(*PackageNode)
	ws := LentCallbackWarnings(e.store, pn)
	// Expect warnings ONLY on BadPkgGlobalRecv and BadRefAlias (lines 12 and 17), NOT on GoodNestedConv or GoodRevive!
	var lines []int
	for _, w := range ws {
		lines = append(lines, w.Line)
	}
	require.Len(t, lines, 2, "expected exactly 2 lend-lint warnings (got lines %v: %v)", lines, ws)
}
