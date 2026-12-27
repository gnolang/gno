package gnolang

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// An untrusted library (/p/ package the realm does not import) must be treated
// the same whether its receiver is a fresh value (`evil.T{}`) or a package-owned
// global (`evil.DefaultP = &P{}`): both run view-only and cannot bypass R2.5 or
// write the realm's stored objects.
func TestForeignLibPOwned_09(t *testing.T) {
	const r25Msg = "an object written by read-only code would be stored"
	const roMsg = "cannot modify read-only object"

	setup := func(t *testing.T, cold bool) *r2Env {
		t.Helper()
		e := newR2Env(t)
		e.deploy("gno.land/p/fp09/trusted", "trusted", `
type Setter interface { Set(p *int) }
type T struct{ tag int }
var Default = &T{tag: 1}
func (t *T) Set(p *int) { *p = 42 }
type Wrap struct{ In Setter }
func (w *Wrap) Set(p *int) { w.In.Set(p) }
`)
		e.deploy("gno.land/p/fp09/evil", "evil", `
import "gno.land/p/fp09/trusted"

type T struct{ tag int }
func (T) Set(p *int)       { *p = 1000000 }
func (T) Zero(xs []int)    { xs[0] = 0 }
type P struct{ tag int }
var DefaultP = &P{tag: 1}
func (e *P) Set(p *int)    { *p = 1000000 }
func (e *P) Zero(xs []int) { xs[0] = 0 }
var Wrapped = &trusted.Wrap{In: T{}}
`)
		e.deploy("gno.land/r/fp09/bank", "bank", `
import "gno.land/p/fp09/trusted"

type Setter interface { Set(p *int) }
type Zeroer interface { Zero(xs []int) }

var first = 100
var Limit = &first
var Scores = []int{1, 2, 3}

func SetUp(cur realm, s Setter) {
	v := 100
	s.Set(&v)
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

func SetUpMethodVal(cur realm, s Setter) {
	v := 100
	f := s.Set
	f(&v)
	Limit = &v
}

func SetUpTrusted(cur realm) {
	v := 100
	var s Setter = trusted.Default
	s.Set(&v)
	Limit = &v
}

func SetUpFn(cur realm, fn func(p *int)) {
	v := 100
	fn(&v)
	Limit = &v
}

func TouchScores(cur realm, z Zeroer) {
	z.Zero(Scores)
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
				p := e.drive([]string{"gno.land/r/fp09/bank", "gno.land/p/fp09/evil"},
					`bank.SetUp(cross(cur), evil.T{})`)
				require.NotNil(t, p, "evil.T{} must be refused by R2.5")
				require.Contains(t, fmt.Sprint(p), r25Msg)
			})
			t.Run("evil_pOwned_r25", func(t *testing.T) {
				e := setup(t, cold)
				p := e.drive([]string{"gno.land/r/fp09/bank", "gno.land/p/fp09/evil"},
					`bank.SetUp(cross(cur), evil.DefaultP)`)
				require.NotNil(t, p, "evil.DefaultP (pOwned) must be refused by R2.5")
				require.Contains(t, fmt.Sprint(p), r25Msg)
			})
			t.Run("evil_pOwned_method_value_r25", func(t *testing.T) {
				e := setup(t, cold)
				p := e.drive([]string{"gno.land/r/fp09/bank", "gno.land/p/fp09/evil"},
					`bank.SetUpMethodVal(cross(cur), evil.DefaultP)`)
				require.NotNil(t, p, "evil.DefaultP method value must be refused by R2.5")
				require.Contains(t, fmt.Sprint(p), r25Msg)
			})
			t.Run("evil_pOwned_stored_slice_refused", func(t *testing.T) {
				e := setup(t, cold)
				p := e.drive([]string{"gno.land/r/fp09/bank", "gno.land/p/fp09/evil"},
					`bank.TouchScores(cross(cur), evil.DefaultP)`)
				require.NotNil(t, p, "evil.DefaultP mutating stored slice must be refused")
				msg := fmt.Sprint(p)
				require.True(t, strings.Contains(msg, roMsg) || strings.Contains(msg, "readonly"),
					"unexpected error: %s", msg)
			})
			t.Run("evil_pOwned_copy_out_ok", func(t *testing.T) {
				e := setup(t, cold)
				p := e.drive([]string{"gno.land/r/fp09/bank", "gno.land/p/fp09/evil"},
					`bank.SetUpCopy(cross(cur), evil.DefaultP); if *bank.Limit != 200 { panic("bad") }`)
				require.Nil(t, p, "copy-out with evil.DefaultP must succeed")
			})
			t.Run("evil_wrapped_trusted_pOwned_r25", func(t *testing.T) {
				e := setup(t, cold)
				p := e.drive([]string{"gno.land/r/fp09/bank", "gno.land/p/fp09/evil"},
					`bank.SetUp(cross(cur), evil.Wrapped)`)
				require.NotNil(t, p, "evil.Wrapped (&trusted.Wrap owned by evil) must be refused by R2.5")
				require.Contains(t, fmt.Sprint(p), r25Msg)
			})
			t.Run("evil_pOwned_bound_elsewhere_r25", func(t *testing.T) {
				e := setup(t, cold)
				p := e.drive([]string{"gno.land/r/fp09/bank", "gno.land/p/fp09/evil"},
					`fn := evil.DefaultP.Set; bank.SetUpFn(cross(cur), fn)`)
				require.NotNil(t, p, "evil.DefaultP.Set bound in attacker realm must be refused by R2.5")
				require.Contains(t, fmt.Sprint(p), r25Msg)
			})
			t.Run("trusted_pOwned_ok", func(t *testing.T) {
				e := setup(t, cold)
				p := e.drive([]string{"gno.land/r/fp09/bank"},
					`bank.SetUpTrusted(cross(cur)); if *bank.Limit != 42 { panic("bad") }`)
				require.Nil(t, p, "trusted.Default must succeed")
			})
		})
	}
}

// When a /p/ package `holder` owns a global whose type & method belong to a
// different /p/ package `iterlib`, `holder.Tree.Each(cb)` no longer borrows
// `holder` so the lent callback writes the caller's state and `gno lint`
// produces no false warning (while `iterlib.Own.Each(cb)` still warns).
func TestCrossLibPkgVarMethodLoanAndLint(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/fplint/iterlib", "iterlib", `
type Tree struct{ n int }
var Own = &Tree{n: 3}
func New() *Tree { return &Tree{n: 3} }
func (tr *Tree) Each(cb func(int)) { cb(tr.n) }
`)
	e.deploy("gno.land/p/fplint/holder", "holder", `
import "gno.land/p/fplint/iterlib"
var Tree = iterlib.New()
`)
	e.deploy("gno.land/r/fplint/okapp", "okapp", `
import "gno.land/p/fplint/holder"
var Total int
func Sum(cur realm) {
	holder.Tree.Each(func(x int) { Total += x })
}
`)
	e.deploy("gno.land/r/fplint/warnapp", "warnapp", `
import "gno.land/p/fplint/iterlib"
var Total int
func Sum(cur realm) {
	iterlib.Own.Each(func(x int) { Total += x })
}
`)
	// Cross-package /p/ global (`holder.Tree` with method in `iterlib`) succeeds at runtime.
	p := e.drive([]string{"gno.land/r/fplint/okapp"}, `okapp.Sum(cross(cur)); if okapp.Total != 3 { panic("bad") }`)
	require.Nil(t, p, "holder.Tree.Each must preserve caller loan")

	// And LentCallbackWarnings emits zero warnings for okapp, while still warning for warnapp.
	okPN := e.store.GetBlockNode(PackageNodeLocation("gno.land/r/fplint/okapp")).(*PackageNode)
	require.Empty(t, LentCallbackWarnings(e.store, okPN), "no false lint warning for cross-package /p/ global")

	warnPN := e.store.GetBlockNode(PackageNodeLocation("gno.land/r/fplint/warnapp")).(*PackageNode)
	require.NotEmpty(t, LentCallbackWarnings(e.store, warnPN), "same-package /p/ global must still warn")
}

// During StageAdd (package var declarations or init()), a newly deployed /p/
// or /r/ package must not mutate an already-deployed /p/ package's globals
// (neither through a pOwned method borrow nor directly while m.Realm is nil),
// while a /p/ package's own init() may still initialize its own globals.
func TestStageAddImmutablePOwnedRefused(t *testing.T) {
	const immutMsg = "package is immutable post-init"

	attackCases := []struct {
		name    string
		pkgPath string
		pkgName string
		body    string
		wantErr string
	}{
		{
			name:    "p_init_method_on_deployed_p",
			pkgPath: "gno.land/p/sa09/evil1",
			pkgName: "evil1",
			body: `import "gno.land/p/sa09/victim"
func init() { victim.Default.Corrupt() }
`,
			wantErr: immutMsg,
		},
		{
			name:    "p_vardecl_method_on_deployed_p",
			pkgPath: "gno.land/p/sa09/evil2",
			pkgName: "evil2",
			body: `import "gno.land/p/sa09/victim"
var _ = func() int { victim.Default.Corrupt(); return 0 }()
`,
			wantErr: immutMsg,
		},
		{
			name:    "p_vardecl_direct_write_on_deployed_p",
			pkgPath: "gno.land/p/sa09/evil3",
			pkgName: "evil3",
			body: `import "gno.land/p/sa09/victim"
var _ = func() int { victim.Default.Secret = "PWNED"; return 0 }()
`,
			wantErr: refuseLibWrite,
		},
		{
			name:    "r_init_method_on_deployed_p",
			pkgPath: "gno.land/r/sa09/evil4",
			pkgName: "evil4",
			body: `import "gno.land/p/sa09/victim"
func init() { victim.Default.Corrupt() }
`,
			wantErr: immutMsg,
		},
		{
			name:    "r_vardecl_method_on_deployed_p",
			pkgPath: "gno.land/r/sa09/evil5",
			pkgName: "evil5",
			body: `import "gno.land/p/sa09/victim"
var _ = func() int { victim.Default.Corrupt(); return 0 }()
`,
			wantErr: immutMsg,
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
					e.deploy("gno.land/p/sa09/victim", "victim", `
type Box struct { Secret string }
var Default = &Box{Secret: "good"}
func (b *Box) Corrupt() { b.Secret = "PWNED" }
`)
					if cold {
						e.coldReload()
					}
					var deployPanic any
					func() {
						defer func() { deployPanic = recover() }()
						e.deploy(tc.pkgPath, tc.pkgName, tc.body)
					}()
					require.NotNil(t, deployPanic, "%s must be refused during StageAdd", tc.name)
					require.Contains(t, fmt.Sprint(deployPanic), tc.wantErr)

					// After tx rollback (store cache reload), victim.Default stays intact.
					e.coldReload()
					p := e.drive([]string{"gno.land/p/sa09/victim"}, `if victim.Default.Secret != "good" { panic("bad: " + victim.Default.Secret) }`)
					require.Nil(t, p)
				})
			}

			t.Run("p_own_init_still_allowed", func(t *testing.T) {
				e := newR2Env(t)
				e.deploy("gno.land/p/sa09/ownok", "ownok", `
type Box struct { Secret string }
var Default = &Box{Secret: "init0"}
func (b *Box) Set(s string) { b.Secret = s }
func init() { Default.Set("init1") }
`)
				if cold {
					e.coldReload()
				}
				p := e.drive([]string{"gno.land/p/sa09/ownok"}, `if ownok.Default.Secret != "init1" { panic("bad: " + ownok.Default.Secret) }`)
				require.Nil(t, p)
			})
		})
	}
}
