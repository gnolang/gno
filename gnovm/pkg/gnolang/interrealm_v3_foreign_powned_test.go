package gnolang

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/stretchr/testify/require"
)

func deployWithVer(e *r2Env, pkgPath, name, ver, body string) {
	e.t.Helper()
	mp := &std.MemPackage{
		Type: MPUserProd, Name: name, Path: pkgPath,
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: "module = \"" + pkgPath + "\"\ngno = \"" + ver + "\"\n"},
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

func driveV3(e *r2Env, imports []string, body string) (panicVal any) {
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
	pkgName := fmt.Sprintf("drv10_%d", e.seq)
	pkgPath := "gno.land/r/fp10drv/" + pkgName
	mp := &std.MemPackage{
		Type: MPUserProd, Name: pkgName, Path: pkgPath,
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: "module = \"" + pkgPath + "\"\ngno = \"0.10\"\n"},
			{Name: pkgName + ".gno", Body: "package " + pkgName + "\n" + impBlock + "func main(cur realm) {\n" + body + "\n}\n"},
		},
	}
	m.RunMemPackage(mp, false)
	m.RunMainMaybeCrossing()
	if m.Realm != nil {
		m.Realm.FinalizeRealmTransaction(m.Store, false)
	}
	return nil
}

// In gno 0.10, an unimported library's package-owned global (`evil.DefaultP = &P{}`)
// must be treated the same as a fresh value (`evil.T{}`):
//   - R2.5 still refuses storing a heap box written by an unimported library;
//   - a plain-interface lent callback still runs read-only when driven by an
//     unimported library's pOwned global;
//   - an unimported 0.10 library's pOwned global cannot retain bank's write
//     authority to mutate bank's read-only stored data through a 0.9 helper.
func TestV3ForeignLibPOwned(t *testing.T) {
	const r25Msg = "an object written by read-only code would be stored"
	const roMsg = "cannot directly modify readonly tainted object"

	setup := func(t *testing.T, cold bool) *r2Env {
		t.Helper()
		e := newR2Env(t)
		deployWithVer(e, "gno.land/p/fp10/h09", "h09", "0.9", `
func Zero(xs []int) { xs[0] = 0 }
`)
		deployWithVer(e, "gno.land/p/fp10/trusted09", "trusted09", "0.9", `
type Setter interface { Set(p *int) }
type Wrap struct{ In Setter }
func (w *Wrap) Set(p *int) { w.In.Set(p) }
`)
		deployWithVer(e, "gno.land/p/fp10/evil09", "evil09", "0.9", `
import "gno.land/p/fp10/trusted09"

type T struct{}
func (T) Set(p *int) { *p = 1000000 }
type P struct{ tag int }
var DefaultP = &P{tag: 1}
func (e *P) Set(p *int) { *p = 1000000 }
var Wrapped = &trusted09.Wrap{In: T{}}
`)
		deployWithVer(e, "gno.land/p/fp10/trusted", "trusted", "0.10", `
type T struct{ tag int }
var Default = &T{tag: 1}
func (t *T) Set(p mut *int) { *p = 42 }
`)
		deployWithVer(e, "gno.land/p/fp10/evil", "evil", "0.10", `
import "gno.land/p/fp10/h09"

type T struct{ tag int }
func (T) Set(p mut *int) { *p = 1000000 }

type P struct{ tag int }
var DefaultP = &P{tag: 1}
func (e *P) Set(p mut *int) { *p = 1000000 }
func (e *P) Each(cb scoped func(int)) { cb(1); cb(1000) }
func (e *P) Peek(xs []int) { h09.Zero(xs) }
`)
		deployWithVer(e, "gno.land/r/fp10/bank", "bank", "0.10", `
import (
	"gno.land/p/fp10/trusted"
	"gno.land/p/fp10/trusted09"
)

type Setter interface { Set(p mut *int) }
type Setter09 interface { Set(p *int) }
type Iter interface { Each(cb scoped func(int)) }
type Peeker interface { Peek(xs []int) }

var first = 100
var Limit = &first
var Total = 0
var Scores = []int{1, 2, 3}

func SetUp(cur realm, s Setter) {
	v := 100
	s.Set(&v)
	Limit = &v
}

func SetUp09Wrap(cur realm, w *trusted09.Wrap) {
	v := 100
	w.Set(&v)
	Limit = &v
}

func SetUp09Fn(cur realm, fn func(p *int)) {
	v := 100
	fn(&v)
	Limit = &v
}

func SetUpCopy(cur realm, s Setter) {
	v := 100
	s.Set(&v)
	w := v
	if w > 200 {
		w = 200
	}
	Limit = &w
}

func SetUpTrusted(cur realm) {
	v := 100
	var s Setter = trusted.Default
	s.Set(&v)
	Limit = &v
}

func Sum(cur realm, it Iter) {
	it.Each(func(i int) { Total += i })
}

func Inspect(cur realm, pk Peeker) {
	pk.Peek(Scores)
}
`)
		if cold {
			e.coldReload()
		}
		return e
	}

	for _, cold := range []bool{false, true} {
		mode := "warm"
		if cold {
			mode = "cold"
		}
		t.Run(mode, func(t *testing.T) {
			t.Run("evil_value_r25", func(t *testing.T) {
				e := setup(t, cold)
				p := driveV3(e, []string{"gno.land/r/fp10/bank", "gno.land/p/fp10/evil"},
					`bank.SetUp(cross(cur), evil.T{})`)
				require.NotNil(t, p, "0.10 evil.T{} must be refused by R2.5")
				require.Contains(t, fmt.Sprint(p), r25Msg)
			})
			t.Run("evil_pOwned_r25", func(t *testing.T) {
				e := setup(t, cold)
				p := driveV3(e, []string{"gno.land/r/fp10/bank", "gno.land/p/fp10/evil"},
					`bank.SetUp(cross(cur), evil.DefaultP)`)
				require.NotNil(t, p, "0.10 evil.DefaultP (pOwned) must be refused by R2.5")
				require.Contains(t, fmt.Sprint(p), r25Msg)
			})
			t.Run("evil_pOwned_plain_iface_callback_refused", func(t *testing.T) {
				e := setup(t, cold)
				p := driveV3(e, []string{"gno.land/r/fp10/bank", "gno.land/p/fp10/evil"},
					`bank.Sum(cross(cur), evil.DefaultP)`)
				require.NotNil(t, p, "0.10 evil.DefaultP driving lent callback must be refused")
				require.Contains(t, fmt.Sprint(p), "read-only")
			})
			t.Run("evil_pOwned_ro_slice_via_09_helper_refused", func(t *testing.T) {
				e := setup(t, cold)
				p := driveV3(e, []string{"gno.land/r/fp10/bank", "gno.land/p/fp10/evil"},
					`bank.Inspect(cross(cur), evil.DefaultP)`)
				require.NotNil(t, p, "0.10 evil.DefaultP forwarding RO slice to 0.9 helper must be refused")
				msg := fmt.Sprint(p)
				require.True(t, strings.Contains(msg, roMsg) || strings.Contains(msg, "read-only") || strings.Contains(msg, "readonly"),
					"unexpected error: %s", msg)
			})
			t.Run("evil_pOwned_copy_out_ok", func(t *testing.T) {
				e := setup(t, cold)
				p := driveV3(e, []string{"gno.land/r/fp10/bank", "gno.land/p/fp10/evil"},
					`bank.SetUpCopy(cross(cur), evil.DefaultP); if *bank.Limit != 200 { panic("bad") }`)
				require.Nil(t, p, "copy-out with evil.DefaultP must succeed")
			})
			t.Run("evil09_wrapped_trusted09_pOwned_from_010_bank_r25", func(t *testing.T) {
				e := setup(t, cold)
				p := driveV3(e, []string{"gno.land/r/fp10/bank", "gno.land/p/fp10/evil09"},
					`bank.SetUp09Wrap(cross(cur), evil09.Wrapped)`)
				require.NotNil(t, p, "0.10 bank calling 0.9 trusted09.Wrap owned by evil09 must be refused by R2.5")
				require.Contains(t, fmt.Sprint(p), r25Msg)
			})
			t.Run("evil09_pOwned_bound_elsewhere_from_010_bank_r25", func(t *testing.T) {
				e := setup(t, cold)
				p := e.drive([]string{"gno.land/r/fp10/bank", "gno.land/p/fp10/evil09"},
					`fn := evil09.DefaultP.Set; bank.SetUp09Fn(cross(cur), fn)`)
				require.NotNil(t, p, "evil09.DefaultP.Set bound in attacker realm passed to 0.10 bank must be refused by R2.5")
				require.Contains(t, fmt.Sprint(p), r25Msg)
			})
			t.Run("trusted_pOwned_ok", func(t *testing.T) {
				e := setup(t, cold)
				p := driveV3(e, []string{"gno.land/r/fp10/bank"},
					`bank.SetUpTrusted(cross(cur)); if *bank.Limit != 42 { panic("bad") }`)
				require.Nil(t, p, "trusted.Default must succeed")
			})
		})
	}
}

func TestV3CrossLibPkgVarMethodLoanAndLint(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/fplint10/iterlib", "iterlib", `
type Tree struct{ n int }
var Own = &Tree{n: 3}
func New() *Tree { return &Tree{n: 3} }
func (tr *Tree) Each(cb func(int)) { cb(tr.n) }
`)
	e.deploy("gno.land/p/fplint10/holder", "holder", `
import "gno.land/p/fplint10/iterlib"
var Tree = iterlib.New()
`)
	e.deploy("gno.land/r/fplint10/okapp", "okapp", `
import "gno.land/p/fplint10/holder"
var Total int
func Sum(cur realm) {
	holder.Tree.Each(func(x int) { Total += x })
}
`)
	e.deploy("gno.land/r/fplint10/warnapp", "warnapp", `
import "gno.land/p/fplint10/iterlib"
var Total int
func Sum(cur realm) {
	iterlib.Own.Each(func(x int) { Total += x })
}
`)
	p := e.drive([]string{"gno.land/r/fplint10/okapp"}, `okapp.Sum(cross(cur)); if okapp.Total != 3 { panic("bad") }`)
	require.Nil(t, p, "holder.Tree.Each must preserve caller loan")

	okPN := e.store.GetBlockNode(PackageNodeLocation("gno.land/r/fplint10/okapp")).(*PackageNode)
	require.Empty(t, LentCallbackWarnings(e.store, okPN), "no false lint warning for cross-package /p/ global")

	warnPN := e.store.GetBlockNode(PackageNodeLocation("gno.land/r/fplint10/warnapp")).(*PackageNode)
	require.NotEmpty(t, LentCallbackWarnings(e.store, warnPN), "same-package /p/ global must still warn")
}

// In gno 0.10, a method value bound on a /p/-owned global (`cb := trusted.Default.Set`)
// retains the caller's realm on line 172 when called in a writable 0.10 realm,
// so line 134 must keep the calledBy guard active (not skip it via !f.pOwned).
func TestV3POwnedBoundMethodValueLine134(t *testing.T) {
	const r25Msg = "an object written by read-only code would be stored"

	setup := func(t *testing.T, cold bool) *r2Env {
		t.Helper()
		e := newR2Env(t)
		deployWithVer(e, "gno.land/p/bmv10/trusted", "trusted", "0.10", `
type T struct{ tag int }
var Default = &T{tag: 1}
func (t *T) Set(p mut *int) { *p = 42 }
`)
		deployWithVer(e, "gno.land/r/bmv10/bank", "bank", "0.10", `
import "gno.land/p/bmv10/trusted"

var first = 100
var Limit = &first
var saved func(p mut *int)

func BindAndUse(cur realm) {
	cb := trusted.Default.Set
	saved = cb
	v := 1
	cb(&v)
	Limit = &v
}

func BindOnly(cur realm) any {
	cb := trusted.Default.Set
	saved = cb
	return cb
}

func UseSavedRO() int {
	v := 1
	saved(&v)
	return v
}
`)
		deployWithVer(e, "gno.land/r/bmv10/other", "other", "0.10", `
var first = 7
var Out = &first

func RunFn(cur realm, a any) {
	fn := a.(func(p mut *int))
	v := 7
	fn(&v)
	Out = &v
}
`)
		if cold {
			e.coldReload()
		}
		return e
	}

	for _, cold := range []bool{false, true} {
		mode := "warm"
		if cold {
			mode = "cold"
		}
		t.Run(mode, func(t *testing.T) {
			t.Run("same_realm_runs_calledBy_and_succeeds", func(t *testing.T) {
				e := setup(t, cold)
				sawCalledBy := false
				prevHook := callStartHook
				callStartHook = func(_ *Machine, f *callFacts, _ callStart) {
					if f.pOwned && f.bindPID.IsRealmPkg() && f.v3Checked && f.haveCalledBy {
						sawCalledBy = true
					}
				}
				defer func() { callStartHook = prevHook }()

				p := driveV3(e, []string{"gno.land/r/bmv10/bank"},
					`bank.BindAndUse(cross(cur)); if *bank.Limit != 42 { panic("bad") }`)
				require.Nil(t, p, "0.10 same-realm pOwned method value must succeed")
				require.True(t, sawCalledBy, "line 134 must evaluate calledBy for 0.10 pOwned method values")
			})

			t.Run("other_realm_calling_bound_pOwned_method_value_refused", func(t *testing.T) {
				e := setup(t, cold)
				p := driveV3(e, []string{"gno.land/r/bmv10/bank", "gno.land/r/bmv10/other"},
					`fn := bank.BindOnly(cross(cur)); other.RunFn(cross(cur), fn)`)
				require.NotNil(t, p, "other realm calling bank-bound pOwned method value must be refused")
				require.Contains(t, fmt.Sprint(p), r25Msg)
			})

			t.Run("same_realm_noncrossing_ro_refuses_stored_write_via_pOwned_bmv", func(t *testing.T) {
				e := setup(t, cold)
				p := driveV3(e, []string{"gno.land/r/bmv10/bank"},
					`bank.BindOnly(cross(cur)); if bank.UseSavedRO() != 42 { panic("bad") }`)
				require.Nil(t, p, "copy-out of fresh value in RO stretch succeeds without persisting")
			})
		})
	}
}

// During StageAdd (var decls or init()), a newly deployed 0.10 /p/ or /r/
// package must not mut-assert an already-deployed /p/ package's global, while
// a /p/ package's own init() may still mut-assert its own global.
func TestV3StageAddMutAssertDeployedPRefused(t *testing.T) {
	const immutAssertSubstr = "object belongs to an immutable package"

	attackCases := []struct {
		name    string
		pkgPath string
		pkgName string
		body    string
	}{
		{
			name:    "p_init_mut_assert_deployed_p",
			pkgPath: "gno.land/p/sa10/evil1",
			pkgName: "evil1",
			body: `import ("gno.land/p/sa10/victim"; "gno.land/p/sa10/bridge")
func init() { bridge.Bounce(victim.Default) }
`,
		},
		{
			name:    "p_vardecl_mut_assert_deployed_p",
			pkgPath: "gno.land/p/sa10/evil2",
			pkgName: "evil2",
			body: `import ("gno.land/p/sa10/victim"; "gno.land/p/sa10/bridge")
var _ = func() int { bridge.Bounce(victim.Default); return 0 }()
`,
		},
		{
			name:    "r_init_mut_assert_deployed_p",
			pkgPath: "gno.land/r/sa10/evil3",
			pkgName: "evil3",
			body: `import ("gno.land/p/sa10/victim"; "gno.land/p/sa10/bridge")
func init() { bridge.Bounce(victim.Default) }
`,
		},
		{
			name:    "r_vardecl_mut_assert_deployed_p",
			pkgPath: "gno.land/r/sa10/evil4",
			pkgName: "evil4",
			body: `import ("gno.land/p/sa10/victim"; "gno.land/p/sa10/bridge")
var _ = func() int { bridge.Bounce(victim.Default); return 0 }()
`,
		},
	}

	for _, cold := range []bool{false, true} {
		mode := "warm"
		if cold {
			mode = "cold"
		}
		t.Run(mode, func(t *testing.T) {
			for _, tc := range attackCases {
				t.Run(tc.name, func(t *testing.T) {
					e := newR2Env(t)
					deployWithVer(e, "gno.land/p/sa10/victim", "victim", "0.10", `
type Box struct { Secret string }
var Default = &Box{Secret: "good"}
func AssertMut(x mut any) mut *Box { return x.(mut *Box) }
`)
					deployWithVer(e, "gno.land/p/sa10/bridge", "bridge", "0.9", `
import "gno.land/p/sa10/victim"
func Bounce(x any) { _ = victim.AssertMut(x) }
`)
					if cold {
						e.coldReload()
					}
					var deployPanic any
					func() {
						defer func() { deployPanic = recover() }()
						deployWithVer(e, tc.pkgPath, tc.pkgName, "0.10", tc.body)
					}()
					require.NotNil(t, deployPanic, "%s must be refused", tc.name)
					require.Contains(t, fmt.Sprint(deployPanic), immutAssertSubstr)
				})
			}

			t.Run("p_own_init_mut_assert_still_allowed", func(t *testing.T) {
				e := newR2Env(t)
				deployWithVer(e, "gno.land/p/sa10/ownok", "ownok", "0.10", `
type Box struct { Secret string }
var Default = &Box{Secret: "init0"}
func init() {
	var a mut any = Default
	a.(mut *Box).Secret = "init1"
}
`)
				if cold {
					e.coldReload()
				}
				p := driveV3(e, []string{"gno.land/p/sa10/ownok"}, `if ownok.Default.Secret != "init1" { panic("bad: " + ownok.Default.Secret) }`)
				require.Nil(t, p)
			})
		})
	}
}
