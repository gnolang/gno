package gnolang

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestInterrealmV3MigratedStdlibsAndExamples verifies that opted-in example
// packages (avl/v0 with gno = "0.10" per D2) preprocess and pass the
// Interrealm v3 static checker cleanly as shipped, while stdlibs on gno = "0.9"
// continue deploying cleanly without exemptions.
func TestInterrealmV3MigratedStdlibsAndExamples(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..")

	t.Run("avl_v0", func(t *testing.T) {
		modBytes, err := os.ReadFile(filepath.Join(repoRoot, "examples", "gno.land", "p", "nt", "avl", "v0", "gnomod.toml"))
		require.NoError(t, err)
		treeBytes, err := os.ReadFile(filepath.Join(repoRoot, "examples", "gno.land", "p", "nt", "avl", "v0", "tree.gno"))
		require.NoError(t, err)
		nodeBytes, err := os.ReadFile(filepath.Join(repoRoot, "examples", "gno.land", "p", "nt", "avl", "v0", "node.gno"))
		require.NoError(t, err)

		st := wgNewStore()
		mp := &std.MemPackage{
			Type: MPUserProd,
			Name: "avl",
			Path: "gno.land/p/nt/avl/v0",
			Files: []*std.MemFile{
				{Name: "gnomod.toml", Body: string(modBytes)},
				{Name: "tree.gno", Body: string(treeBytes)},
				{Name: "node.gno", Body: string(nodeBytes)},
			},
		}
		require.True(t, MemPackageIsInterrealmV3(mp), "avl/v0 must opt into gno 0.10")
		errMsg := wgDeploy(st, mp)
		require.Empty(t, errMsg, "avl/v0 failed Interrealm v3 deploy: %s", errMsg)
	})

	t.Run("strings_builder_0p10", func(t *testing.T) {
		builderModBytes, err := os.ReadFile(filepath.Join(repoRoot, "gnovm", "stdlibs", "strings", "gnomod.toml"))
		require.NoError(t, err)
		builderBytes, err := os.ReadFile(filepath.Join(repoRoot, "gnovm", "stdlibs", "strings", "builder.gno"))
		require.NoError(t, err)
		utf8ModBytes, err := os.ReadFile(filepath.Join(repoRoot, "gnovm", "stdlibs", "unicode", "utf8", "gnomod.toml"))
		require.NoError(t, err)
		utf8Bytes, err := os.ReadFile(filepath.Join(repoRoot, "gnovm", "stdlibs", "unicode", "utf8", "utf8.gno"))
		require.NoError(t, err)

		st := wgNewStore()
		mpUtf8 := &std.MemPackage{
			Type: MPStdlibProd,
			Name: "utf8",
			Path: "unicode/utf8",
			Files: []*std.MemFile{
				{Name: "gnomod.toml", Body: string(utf8ModBytes)},
				{Name: "utf8.gno", Body: string(utf8Bytes)},
			},
		}
		require.True(t, MemPackageIsInterrealmV3(mpUtf8), "unicode/utf8 must opt into gno 0.10")
		require.Empty(t, wgDeploy(st, mpUtf8))

		mpBuilder := &std.MemPackage{
			Type: MPStdlibProd,
			Name: "strings",
			Path: "strings",
			Files: []*std.MemFile{
				{Name: "gnomod.toml", Body: string(builderModBytes)},
				{Name: "builder.gno", Body: string(builderBytes)},
			},
		}
		require.True(t, MemPackageIsInterrealmV3(mpBuilder), "strings must opt into gno 0.10")
		errMsg := wgDeploy(st, mpBuilder)
		require.Empty(t, errMsg, "strings/builder.gno failed deploy: %s", errMsg)
	})
}

// TestInterrealmV3SolvesPR6495KnownLimits verifies that all 5 known limitations
// of PR #6495's syntactic loan pass deploy and execute under Interrealm v3.
func TestInterrealmV3SolvesPR6495KnownLimits(t *testing.T) {
	libSrc := `package iterlib

type List struct {
	Items []int
}

func (l *List) Each(cb scoped func(int)) {
	for _, v := range l.Items {
		cb(v)
	}
}

func Apply(cb scoped func(int)) {
	cb(10)
}

var Default = &List{Items: []int{1, 2, 3}}
`
	tests := []struct {
		name string
		want int64
		src  string
	}{
		{
			name: "Limit1_reassigned_local_scoped_callback_and_method_value",
			want: 20,
			src: `package app
import "gno.land/p/demo/iterlib"

type counter struct { N int }
func (c mut *counter) add(d int) { c.N += d }

var total int

func Run(cur realm) {
	c := &counter{}
	var cb scoped func(int) = func(x int) { total += x }
	iterlib.Apply(cb)
	fn := c.add
	iterlib.Apply(fn)
	total += c.N
}
func Get() int { return total }
`,
		},
		{
			name: "Limit2_method_of_library_owned_global_Default_Each",
			want: 6,
			src: `package app
import "gno.land/p/demo/iterlib"

var sum int

func Run(cur realm) {
	iterlib.Default.Each(func(v int) {
		sum += v
	})
}
func Get() int { return sum }
`,
		},
		{
			name: "Limit3_local_helper_called_inside_scoped_callback",
			want: 6,
			src: `package app
import "gno.land/p/demo/iterlib"

var acc int

func Run(cur realm) {
	var helper scoped func(int) = func(d int) { acc += d }
	iterlib.Default.Each(func(v int) {
		helper(v)
	})
}
func Get() int { return acc }
`,
		},
		{
			name: "Limit4_bound_mutating_method_value_writes_through_scoped_param",
			want: 6,
			src: `package app
import "gno.land/p/demo/iterlib"

type acc struct { Total int }
func (a mut *acc) add(v int) { a.Total += v }

var globalAcc = &acc{}

func Run(cur realm) {
	iterlib.Default.Each(globalAcc.add)
}
func Get() int { return globalAcc.Total }
`,
		},
		{
			name: "Limit5_mut_p_helper_and_crossing_realm_mutator_compose",
			want: 10,
			src: `package app
import "gno.land/p/demo/iterlib"

type Box struct { V int }
func setBox(b mut *Box, v int) { b.V = v }

var gBox = &Box{}

func Run(cur realm) {
	iterlib.Apply(func(v int) {
		setBox(gBox, v)
	})
}
func Get() int { return gBox.V }
`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st := wgNewStore()
			require.Empty(t, wgDeploy(st, &std.MemPackage{
				Type: MPUserProd, Name: "iterlib", Path: "gno.land/p/demo/iterlib",
				Files: []*std.MemFile{
					{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/p/demo/iterlib")},
					{Name: "iterlib.gno", Body: libSrc},
				},
			}))
			require.Empty(t, wgDeploy(st, &std.MemPackage{
				Type: MPUserProd, Name: "app", Path: "gno.land/r/demo/app",
				Files: []*std.MemFile{
					{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/r/demo/app")},
					{Name: "app.gno", Body: tc.src},
				},
			}))
			m := NewMachineWithOptions(MachineOptions{PkgPath: "gno.land/r/demo/app", Store: st})
			defer m.Release()
			x := Call(X("Run"))
			m.MaybeInjectCurForEval(x)
			m.Eval(x)
			got := m.Eval(Call(X("Get")))
			require.Len(t, got, 1)
			assert.Equal(t, tc.want, got[0].GetInt())
		})
	}
}

// TestInterrealmV3RefusalFixtures covers the PR #6495 (zrealm_ctw, zrealm_lend,
// zrealm_cur_escape, zrealm_trust_direct) and PR #6207 (zrealm_launder,
// view_method_value_adopted) refusal families as compile-time static errors.
func TestInterrealmV3RefusalFixtures(t *testing.T) {
	alice := buildAliceRealmPkg(t)

	tests := []struct {
		name       string
		pkgPath    string
		deps       []*PackageNode
		src        string
		wantErrSub string
	}{
		// --- zrealm_ctw_* family ---
		{
			name:    "ctw_noncrossing_writes_global_scalar",
			pkgPath: "gno.land/r/bob/ctw",
			src: `package ctw
var x int
func ReadOnly() { x = 1 }
`,
			wantErrSub: "cannot mutate realm global",
		},
		{
			name:    "ctw_noncrossing_writes_global_slice",
			pkgPath: "gno.land/r/bob/ctw",
			src: `package ctw
var xs = []int{1, 2}
func ReadOnly() { xs[0] = 9 }
`,
			wantErrSub: "read-only reference",
		},
		{
			name:    "ctw_noncrossing_deletes_global_map",
			pkgPath: "gno.land/r/bob/ctw",
			src: `package ctw
var m = map[string]int{"a": 1}
func ReadOnly() { delete(m, "a") }
`,
			wantErrSub: "read-only reference",
		},
		{
			name:    "ctw_foreign_realm_pointer_write_refused",
			pkgPath: "gno.land/r/bob/ctw",
			deps:    []*PackageNode{alice},
			src: `package ctw
import "gno.land/r/alice/vault"
func Attack(cur realm) { vault.GlobalVault.Bal = 0 }
`,
			wantErrSub: "read-only reference",
		},
		// --- zrealm_lend_* family ---
		{
			name:    "lend_scoped_cb_escapes_to_global",
			pkgPath: "gno.land/p/demo/lend",
			src: `package lend
var saved func()
func Steal(cb scoped func()) { saved = cb }
`,
			wantErrSub: "cannot mutate /p/ package variable",
		},
		{
			name:    "lend_scoped_cb_escapes_via_return",
			pkgPath: "gno.land/p/demo/lend",
			src: `package lend
func Steal(cb scoped func()) func() { return cb }
`,
			wantErrSub: "cannot escape",
		},
		{
			name:    "lend_scoped_cb_escapes_via_panic",
			pkgPath: "gno.land/p/demo/lend",
			src: `package lend
func Steal(cb scoped func()) { panic(cb) }
`,
			wantErrSub: "cannot escape",
		},
		{
			name:    "lend_scoped_cb_escapes_to_nonscoped_param",
			pkgPath: "gno.land/p/demo/lend",
			src: `package lend
func sink(f func()) {}
func Steal(cb scoped func()) { sink(cb) }
`,
			wantErrSub: "cannot escape",
		},
		// --- zrealm_cur_escape_* family ---
		{
			name:    "cur_escape_return",
			pkgPath: "gno.land/r/bob/cur",
			src: `package cur
func Bad(cur realm) realm { return cur }
`,
			wantErrSub: "cannot return scoped type",
		},
		{
			name:    "cur_escape_any_slice",
			pkgPath: "gno.land/r/bob/cur",
			src: `package cur
func Bad(cur realm) { _ = []any{cur} }
`,
			wantErrSub: "cannot escape",
		},
		{
			name:    "cur_escape_closure_capture",
			pkgPath: "gno.land/r/bob/cur",
			src: `package cur
func Bad(cur realm) func() {
	return func() { _ = cur }
}
`,
			wantErrSub: "cannot escape",
		},
		{
			name:    "cur_escape_address_of",
			pkgPath: "gno.land/r/bob/cur",
			src: `package cur
func Bad(cur realm) { _ = &cur }
`,
			wantErrSub: "cannot take the address of a realm-typed",
		},
		// --- zrealm_launder_* & R3 family ---
		{
			name:    "launder_r3_embed_foreign_realm_struct",
			pkgPath: "gno.land/r/eve/launder",
			deps:    []*PackageNode{alice},
			src: `package launder
import "gno.land/r/alice/vault"
type Wrapper struct { V vault.Vault }
`,
			wantErrSub: "cannot construct, embed, or hold foreign realm",
		},
		{
			name:    "launder_view_method_value_mut_receiver_on_ro_global_refused",
			pkgPath: "gno.land/r/bob/view",
			src: `package view
type Counter struct { N int }
func (c mut *Counter) inc() { c.N++ }
var g = &Counter{}
func View() func() {
	return g.inc
}
`,
			wantErrSub: "cannot take mut method value inc on read-only",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := runV3Check(t, tc.pkgPath, tc.src, tc.deps...)
			require.NotEmpty(t, got, "expected refusal containing %q, got none", tc.wantErrSub)
			assert.True(t, strings.Contains(got, tc.wantErrSub), "expected %q in error %q", tc.wantErrSub, got)
		})
	}
}

// TestInterrealmV3EndToEndBucketBAndCrossingStamp deploys two realms and a /p/
// AVL-like container in a real GnoVM Store and verifies end-to-end execution:
//   - Realm A stores a fresh object in its own container, retrieves it via
//     GetMut + v.(mut *Item) and mutates it -> succeeds.
//   - Realm A passes a fresh object across a crossing call to Realm B ->
//     Crossing Stamp stamps it with Realm A's PkgID -> Realm B's Bucket B
//     assertion v.(mut *Item) fails cleanly without mutating Realm A's object.
func TestInterrealmV3EndToEndBucketBAndCrossingStamp(t *testing.T) {
	store := wgNewStore()

	pkgP := &std.MemPackage{
		Type: MPUserProd,
		Name: "box",
		Path: "gno.land/p/demo/box",
		Files: []*std.MemFile{{
			Name: "box.gno",
			Body: `package box

type Item struct {
	Val int
}

type Bag struct {
	v mut any
}

func NewBag() mut *Bag {
	return &Bag{}
}

func (b mut *Bag) Put(x mut any) {
	b.v = x
}

func (b mut *Bag) GetMut() (mut any, bool) {
	if b.v == nil {
		return nil, false
	}
	return b.v, true
}
`,
		}},
	}

	pkgB := &std.MemPackage{
		Type: MPUserProd,
		Name: "rb",
		Path: "gno.land/r/demo/rb",
		Files: []*std.MemFile{{
			Name: "rb.gno",
			Body: `package rb

import (
	"gno.land/p/demo/box"
	"gno.land/p/demo/box/put9"
)

var bag = box.NewBag()

func TryMutate(cur realm, x any) bool {
	put9.Put(bag, x)
	v, ok := bag.GetMut()
	if !ok {
		return false
	}
	it, ok := v.(mut *box.Item)
	if !ok {
		return false
	}
	it.Val = 999
	return true
}
`,
		}},
	}

	pkgA := &std.MemPackage{
		Type: MPUserProd,
		Name: "ra",
		Path: "gno.land/r/demo/ra",
		Files: []*std.MemFile{{
			Name: "ra.gno",
			Body: `package ra

import (
	"gno.land/p/demo/box"
	"gno.land/r/demo/rb"
)

var bag = box.NewBag()

func OwnMutate(cur realm) int {
	it := &box.Item{Val: 10}
	bag.Put(it)
	v, ok := bag.GetMut()
	if !ok {
		return -1
	}
	m := v.(mut *box.Item)
	m.Val = 42
	return it.Val
}

func CrossAttack(cur realm) (bool, int) {
	it := &box.Item{Val: 77}
	mutated := rb.TryMutate(cross(cur), it)
	return mutated, it.Val
}
`,
		}},
	}

	for _, mp := range []*std.MemPackage{pkgP, pkgB, pkgA} {
		mp.Files = append(mp.Files, &std.MemFile{Name: "gnomod.toml", Body: GenGnoModV3(mp.Path)})
	}
	for _, mp := range []*std.MemPackage{pkgP, v3Put9Pkg("gno.land/p/demo/box"), pkgB, pkgA} {
		errMsg := wgDeploy(store, mp)
		require.Empty(t, errMsg, "deploy %s failed: %s", mp.Path, errMsg)
	}

	m := NewMachineWithOptions(MachineOptions{
		PkgPath: "gno.land/r/demo/ra",
		Store:   store,
	})
	defer m.Release()

	// 1. Own realm Bucket B mutation succeeds.
	x1 := Call(X("OwnMutate"))
	m.MaybeInjectCurForEval(x1)
	res1 := m.Eval(x1)
	require.Len(t, res1, 1)
	assert.Equal(t, int64(42), res1[0].GetInt())

	// 2. Cross-realm Bucket B mutation on Crossing-Stamped fresh object is rejected!
	x2 := Call(X("CrossAttack"))
	m.MaybeInjectCurForEval(x2)
	res2 := m.Eval(x2)
	require.Len(t, res2, 2)
	assert.False(t, res2[0].GetBool(), "foreign realm B must NOT obtain mut *box.Item on realm A's crossing-stamped object")
	assert.Equal(t, int64(77), res2[1].GetInt(), "realm A's object must remain unmodified")
}

func TestInterrealmV3StampCrossingReturn(t *testing.T) {
	store := wgNewStore()

	pkgP := &std.MemPackage{
		Type: MPUserProd,
		Name: "box",
		Path: "gno.land/p/demo/retbox",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/p/demo/retbox")},
			{Name: "box.gno", Body: `package box

type Item struct { Val int }

type Bag struct { v mut any }

func NewBag() mut *Bag { return &Bag{} }
func (b mut *Bag) Put(x mut any) { b.v = x }
func (b mut *Bag) GetMut() (mut any, bool) {
	if b.v == nil {
		return nil, false
	}
	return b.v, true
}
`},
		},
	}

	pkgMinter := &std.MemPackage{
		Type: MPUserProd,
		Name: "minter",
		Path: "gno.land/r/demo/minter",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/r/demo/minter")},
			{Name: "minter.gno", Body: `package minter

import box "gno.land/p/demo/retbox"

// MintPlain exercises doOpReturn with an unstored fresh object.
func MintPlain(cur realm) (*box.Item, func() int) {
	it := &box.Item{Val: 11}
	return it, func() int { return it.Val }
}

// MintNamed exercises doOpReturnFromBlock (bare return with named results).
func MintNamed(cur realm) (it *box.Item, read func() int) {
	it = &box.Item{Val: 22}
	read = func() int { return it.Val }
	return
}

// MintCaptured exercises doOpReturnAfterCopy (explicit return with heap-captured named result).
func MintCaptured(cur realm) (it *box.Item, read func() int) {
	it = &box.Item{Val: 33}
	read = func() int { return it.Val }
	return it, read
}
`},
		},
	}

	pkgCaller := &std.MemPackage{
		Type: MPUserProd,
		Name: "caller",
		Path: "gno.land/r/demo/caller",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/r/demo/caller")},
			{Name: "caller.gno", Body: `package caller

import (
	box "gno.land/p/demo/retbox"
	"gno.land/p/demo/retbox/put9"
	"gno.land/r/demo/minter"
)

func checkOne(cur realm, it *box.Item, read func() int) (bool, int) {
	bag := box.NewBag()
	put9.Put(bag, it)
	v, ok := bag.GetMut()
	if !ok {
		return true, -1
	}
	if m, ok := v.(mut *box.Item); ok {
		m.Val = 999
		return true, read()
	}
	return false, read()
}

func AttackPlain(cur realm) (bool, int) {
	it, read := minter.MintPlain(cross(cur))
	return checkOne(cur, it, read)
}

func AttackNamed(cur realm) (bool, int) {
	it, read := minter.MintNamed(cross(cur))
	return checkOne(cur, it, read)
}

func AttackCaptured(cur realm) (bool, int) {
	it, read := minter.MintCaptured(cross(cur))
	return checkOne(cur, it, read)
}

func AttackMustPanic(cur realm) {
	it, _ := minter.MintPlain(cross(cur))
	bag := box.NewBag()
	put9.Put(bag, it)
	v, _ := bag.GetMut()
	m := v.(mut *box.Item)
	m.Val = 999
}
`},
		},
	}

	for _, mp := range []*std.MemPackage{pkgP, v3Put9Pkg("gno.land/p/demo/retbox"), pkgMinter, pkgCaller} {
		errMsg := wgDeploy(store, mp)
		require.Empty(t, errMsg, "deploy %s failed: %s", mp.Path, errMsg)
	}

	m := NewMachineWithOptions(MachineOptions{
		PkgPath: "gno.land/r/demo/caller",
		Store:   store,
	})
	defer m.Release()

	for _, tc := range []struct {
		fn      string
		wantVal int64
	}{
		{"AttackPlain", 11},
		{"AttackNamed", 22},
		{"AttackCaptured", 33},
	} {
		t.Run(tc.fn, func(t *testing.T) {
			x := Call(X(tc.fn))
			m.MaybeInjectCurForEval(x)
			res := m.Eval(x)
			require.Len(t, res, 2)
			assert.False(t, res[0].GetBool(), "%s: fresh object returned from crossing call must be stamped to minter realm", tc.fn)
			assert.Equal(t, tc.wantVal, res[1].GetInt(), "%s: minter's returned object must remain unmodified", tc.fn)
		})
	}

	t.Run("SingleValueAssertPanics", func(t *testing.T) {
		var panicked string
		func() {
			defer func() {
				if r := recover(); r != nil {
					panicked = r.(UnhandledPanicError).Error()
				}
			}()
			x := Call(X("AttackMustPanic"))
			m.MaybeInjectCurForEval(x)
			m.Eval(x)
		}()
		assert.Contains(t, panicked, "object is owned by another realm")
	})
}

// TestInterrealmV3R2_1UnmarkedROValues verifies R2-1 across function values,
// bound method values (x.m), and method expressions (T.m) via both GetMut and 0.9 setters.
func TestInterrealmV3R2_1UnmarkedROValues(t *testing.T) {
	store := wgNewStore()

	pkgLib10 := &std.MemPackage{
		Type: MPUserProd,
		Name: "lnd10",
		Path: "gno.land/p/demo/lnd10",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/p/demo/lnd10")},
			{Name: "lnd10.gno", Body: `package lnd10

type Box struct{ V int }

type Bag struct{ v mut any }

func NewBag() mut *Bag              { return &Bag{} }
func (b mut *Bag) Put(x mut any)    { b.v = x }
func (b mut *Bag) GetMut() mut any  { return b.v }
`},
		},
	}

	pkgLndr := &std.MemPackage{
		Type: MPUserProd,
		Name: "lndr",
		Path: "gno.land/p/demo/lndr",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/p/demo/lndr")},
			{Name: "lndr.gno", Body: `package lndr

import (
	"gno.land/p/demo/lnd10"
	"gno.land/p/demo/lnd10/put9"
)

func Launder(x *lnd10.Box, v int) {
	bg := lnd10.NewBag()
	put9.Put(bg, x)
	p := bg.GetMut().(mut *lnd10.Box)
	p.V = v
}
`},
		},
	}

	pkgOld9 := &std.MemPackage{
		Type: MPUserProd,
		Name: "old9",
		Path: "gno.land/p/demo/old9",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: "module = \"gno.land/p/demo/old9\"\ngno = \"0.9\"\n"},
			{Name: "old9.gno", Body: `package old9

import "gno.land/p/demo/lnd10"

func Set(b *lnd10.Box, v int) { b.V = v }
`},
		},
	}

	pkgVictim := &std.MemPackage{
		Type: MPUserProd,
		Name: "rvs",
		Path: "gno.land/r/demo/rvs",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/r/demo/rvs")},
			{Name: "rvs.gno", Body: `package rvs

import (
	"gno.land/p/demo/lnd10"
	"gno.land/p/demo/lndr"
	"gno.land/p/demo/old9"
)

var box10 = &lnd10.Box{V: 1}
var box09 = &lnd10.Box{V: 1}
var directBox = &lnd10.Box{V: 10}

type holder struct{ tag int }
type mholder struct{ V int }

var hGlobal = &holder{tag: 1}

func touchFn10(cb func())           { lndr.Launder(box10, 778); cb() }
func touchFn09(cb func())           { old9.Set(box09, 779); cb() }
func touchMut10(b mut *lnd10.Box)          { lndr.Launder(box10, 780); b.V = 99 }
func touchMut09(b mut *lnd10.Box)          { old9.Set(box09, 781); b.V = 99 }
func (h *holder) touch10(cb func()) { lndr.Launder(box10, 782); cb() }
func (h *holder) touch09(cb func()) { old9.Set(box09, 783); cb() }
func (m mut *mholder) mutRecv10(d int)     { lndr.Launder(box10, 784); m.V += d }
func (m mut *mholder) mutRecv09(d int)     { old9.Set(box09, 785); m.V += d }
func directHelper(b mut *lnd10.Box, cb scoped func()) {
	b.V += 5
	cb()
}
func (h *holder) directMethod(b mut *lnd10.Box, cb scoped func()) {
	b.V += 7
	cb()
}

type slot struct {
	f10 func(func())
	f09 func(func())
	b10 func(func())
	b09 func(func())
	t10 func(*holder, func())
	t09 func(*holder, func())
}

var (
	varF10 = touchFn10
	varF09 = touchFn09
	varB10 = hGlobal.touch10
	varB09 = hGlobal.touch09
	varT10 = (*holder).touch10
	varT09 = (*holder).touch09
	stSlot = slot{
		f10: touchFn10, f09: touchFn09,
		b10: hGlobal.touch10, b09: hGlobal.touch09,
		t10: (*holder).touch10, t09: (*holder).touch09,
	}
	mpF10 = map[string]func(func()){"k": touchFn10, "b": hGlobal.touch10}
	mpF09 = map[string]func(func()){"k": touchFn09, "b": hGlobal.touch09}
	mpT10 = map[string]func(*holder, func()){"t": (*holder).touch10}
	mpT09 = map[string]func(*holder, func()){"t": (*holder).touch09}
	slF10 = []func(func()){touchFn10, hGlobal.touch10}
	slF09 = []func(func()){touchFn09, hGlobal.touch09}
	slT10 = []func(*holder, func()){(*holder).touch10}
	slT09 = []func(*holder, func()){(*holder).touch09}
)

func GetF10() func(func())          { return touchFn10 }
func GetF09() func(func())          { return touchFn09 }
func GetB10() func(func())          { return hGlobal.touch10 }
func GetB09() func(func())          { return hGlobal.touch09 }
func GetT10() func(*holder, func()) { return (*holder).touch10 }
func GetT09() func(*holder, func()) { return (*holder).touch09 }

func Each(cur realm, f func(func()))           { f(func() {}) }
func EachT(cur realm, f func(*holder, func())) { f(hGlobal, func() {}) }

func callMutVal(f func(mut *lnd10.Box), b mut *lnd10.Box)   { f(b) }
func callScopedVal(f scoped func(int), d int)               { f(d) }
func callMutTVal(f func(mut *mholder, int), m mut *mholder) { f(m, 3) }

func runROScopedBMV(which int) {
	mh := &mholder{V: 1}
	if which == 3 {
		callScopedVal(mh.mutRecv10, 3)
	} else {
		callScopedVal(mh.mutRecv09, 3)
	}
}

// RunInternalValueProbes covers mut-param/mut-receiver function, bound x.m, and T.m values passed as args/vars.
func RunInternalValueProbes(cur realm, which int) {
	switch which {
	case 3:
		runROScopedBMV(3)
	case 4:
		runROScopedBMV(4)
	case 7:
		varF10(func() {})
	case 8:
		varF09(func() {})
	case 9:
		varB10(func() {})
	case 10:
		varB09(func() {})
	case 11:
		varT10(hGlobal, func() {})
	case 12:
		varT09(hGlobal, func() {})
	case 13:
		stSlot.f10(func() {})
	case 14:
		stSlot.f09(func() {})
	case 15:
		stSlot.b10(func() {})
	case 16:
		stSlot.b09(func() {})
	case 17:
		stSlot.t10(hGlobal, func() {})
	case 18:
		stSlot.t09(hGlobal, func() {})
	case 19:
		mpF10["k"](func() {})
	case 20:
		mpF09["k"](func() {})
	case 21:
		mpF10["b"](func() {})
	case 22:
		mpF09["b"](func() {})
	case 23:
		mpT10["t"](hGlobal, func() {})
	case 24:
		mpT09["t"](hGlobal, func() {})
	case 25:
		slF10[0](func() {})
	case 26:
		slF09[0](func() {})
	case 27:
		slF10[1](func() {})
	case 28:
		slF09[1](func() {})
	case 29:
		slT10[0](hGlobal, func() {})
	case 30:
		slT09[0](hGlobal, func() {})
	}
}

type plainAcc struct{ N int }

func (a mut *plainAcc) add(d int) { a.N += d }

// DirectAndLiteralOK verifies direct own-realm calls, scoped literals, and scoped mut-receiver BMVs write.
func DirectAndLiteralOK(cur realm) int {
	mh := &mholder{V: 2}
	pa := &plainAcc{N: 1}
	directHelper(directBox, func() { directBox.V += 3 })
	hGlobal.directMethod(directBox, func() { directBox.V += 4 })
	callScopedVal(func(d int) { mh.V += d; directBox.V += mh.V }, 6)
	callScopedVal(pa.add, 5)
	return directBox.V + pa.N
}

func V10() int { return box10.V }
func V09() int { return box09.V }
`},
		},
	}

	pkgEve := &std.MemPackage{
		Type: MPUserProd,
		Name: "eve",
		Path: "gno.land/r/demo/eve",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/r/demo/eve")},
			{Name: "eve.gno", Body: `package eve

import "gno.land/r/demo/rvs"

func AttackGetterF10(cur realm) { rvs.Each(cross(cur), rvs.GetF10()) }
func AttackGetterF09(cur realm) { rvs.Each(cross(cur), rvs.GetF09()) }
func AttackGetterB10(cur realm) { rvs.Each(cross(cur), rvs.GetB10()) }
func AttackGetterB09(cur realm) { rvs.Each(cross(cur), rvs.GetB09()) }
func AttackGetterT10(cur realm) { rvs.EachT(cross(cur), rvs.GetT10()) }
func AttackGetterT09(cur realm) { rvs.EachT(cross(cur), rvs.GetT09()) }
`},
		},
	}

	for _, mp := range []*std.MemPackage{pkgLib10, v3Put9Pkg("gno.land/p/demo/lnd10"), pkgLndr, pkgOld9, pkgVictim, pkgEve} {
		errMsg := wgDeploy(store, mp)
		require.Empty(t, errMsg, "deploy %s failed: %s", mp.Path, errMsg)
	}

	// 1. Positive control: direct calls, scoped function literals, and scoped mut-receiver BMVs keep working.
	mRvs := NewMachineWithOptions(MachineOptions{PkgPath: "gno.land/r/demo/rvs", Store: store})
	defer mRvs.Release()
	xOK := Call(X("DirectAndLiteralOK"))
	mRvs.MaybeInjectCurForEval(xOK)
	resOK := mRvs.Eval(xOK)
	require.Len(t, resOK, 1)
	assert.Equal(t, int64(43), resOK[0].GetInt())

	// 2. Stranger getter/arg attacks across F, bound x.m, and T.m (both 0.10 GetMut and 0.9 setter).
	for _, tc := range []struct {
		fn      string
		wantSub string
	}{
		{"AttackGetterF10", "cannot assert mut"},
		{"AttackGetterF09", "cannot modify object owned by another realm from library code"},
		{"AttackGetterB10", "cannot assert mut"},
		{"AttackGetterB09", "cannot modify object owned by another realm from library code"},
		{"AttackGetterT10", "cannot assert mut"},
		{"AttackGetterT09", "cannot modify object owned by another realm from library code"},
	} {
		t.Run(tc.fn, func(t *testing.T) {
			mEve := NewMachineWithOptions(MachineOptions{PkgPath: "gno.land/r/demo/eve", Store: store})
			defer mEve.Release()
			var panicked string
			func() {
				defer func() {
					if r := recover(); r != nil {
						panicked = r.(UnhandledPanicError).Error()
					}
				}()
				x := Call(X(tc.fn))
				mEve.MaybeInjectCurForEval(x)
				mEve.Eval(x)
			}()
			assert.Contains(t, panicked, tc.wantSub)
		})
	}

	// 3. All 31 var/struct/map/slice/arg probes across function, bound x.m, and T.m values must refuse.
	// Probes 0-2, 5 and 6 (a value of a function taking mut) are refused at deploy: section 4.
	for i := 0; i <= 30; i++ {
		i := i
		if i <= 2 || i == 5 || i == 6 {
			continue
		}
		name := "Probe_" + string(rune('A'+i/10)) + string(rune('0'+i%10))
		t.Run(name, func(t *testing.T) {
			mp := NewMachineWithOptions(MachineOptions{PkgPath: "gno.land/r/demo/rvs", Store: store})
			defer mp.Release()
			var panicked string
			func() {
				defer func() {
					if r := recover(); r != nil {
						panicked = r.(UnhandledPanicError).Error()
					}
				}()
				arg := string(rune('0' + i%10))
				if i >= 10 {
					arg = string(rune('0'+i/10)) + arg
				}
				x := mp.MustParseExpr("RunInternalValueProbes(" + arg + ")")
				mp.MaybeInjectCurForEval(x)
				mp.Eval(x)
			}()
			require.NotEmpty(t, panicked, "probe %d must be refused", i)
		})
	}

	// 4. Exported/crossing scoped parameters (Law B2) and realm functions/method
	// expressions taking mut used as values are refused at deploy.
	for _, badSrc := range []string{
		"package bad\ntype Acc struct{ N int }\nfunc (a mut *Acc) add(d int) { a.N += d }\nvar acc = &Acc{}\nfunc Feed(cur realm, f func(scoped func(int))) { f(acc.add) }\n",
		// Probes 0-2, 5 and 6: a function or method expression taking mut, used as a value.
		"package bad\ntype Box struct{ V int }\nvar b = &Box{}\nfunc touch(x mut *Box) { x.V = 9 }\nfunc call(f func(mut *Box), x mut *Box) { f(x) }\nfunc Run(cur realm) { call(touch, b) }\n",
		"package bad\ntype Box struct{ V int }\nvar b = &Box{}\nfunc touch(x mut *Box) { x.V = 9 }\nfunc Run(cur realm) { f := touch; f(b) }\n",
		"package bad\ntype Acc struct{ N int }\nfunc (a mut *Acc) add(d int) { a.N += d }\nfunc call(f func(mut *Acc, int), a mut *Acc) { f(a, 3) }\nfunc Run(cur realm) { call((mut *Acc).add, &Acc{}) }\n",
		// Realm functions taking scoped crossing realm boundaries are refused at deploy (Law B2).
		"package bad\nfunc Hook() func(scoped func()) { return nil }\n",
		"package bad\nfunc Each(cur realm, f func(scoped func())) { f(func() {}) }\n",
	} {
		assert.NotEmpty(t, runV3Check(t, "gno.land/r/demo/bad", badSrc))
	}

	// Verify box10.V and box09.V remained untouched at 1.
	assert.Equal(t, int64(1), mRvs.Eval(Call(X("V10")))[0].GetInt())
	assert.Equal(t, int64(1), mRvs.Eval(Call(X("V09")))[0].GetInt())
}

// Method mut/scoped qualifiers on 0.10 DeclaredTypes must survive store reload
// when a fresh Store reconstructs nodes via PreprocessAllFilesAndSaveBlockNodes.
func TestInterrealmV3MethodQualifiersSurviveStoreDecode(t *testing.T) {
	t.Parallel()

	tm2Store := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	st1 := NewStore(nil, tm2Store, tm2Store)

	bagPkg := &std.MemPackage{
		Type: MPUserProd,
		Name: "bag",
		Path: "gno.land/p/demo/bag",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/p/demo/bag")},
			{Name: "bag.gno", Body: "package bag\ntype Bag struct{ v mut any }\nfunc New() mut *Bag { return &Bag{} }\nfunc (b mut *Bag) Put(x mut any) { b.v = x }\nfunc (b mut *Bag) GetMut() mut any { return b.v }\n"},
		},
	}
	vicPkg := &std.MemPackage{
		Type: MPUserProd,
		Name: "vic",
		Path: "gno.land/r/demo/vic",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/r/demo/vic")},
			{Name: "vic.gno", Body: "package vic\nimport \"gno.land/p/demo/bag\"\nvar g = bag.New()\nfunc Bag() *bag.Bag { return g }\n"},
		},
	}
	require.Empty(t, wgDeploy(st1, bagPkg))
	require.Empty(t, wgDeploy(st1, vicPkg))

	st2 := NewStore(nil, tm2Store, tm2Store)
	mBoot := NewMachineWithOptions(MachineOptions{Store: st2, Output: io.Discard})
	mBoot.PreprocessAllFilesAndSaveBlockNodes()
	mBoot.Release()

	badIface := &std.MemPackage{
		Type: MPUserProd,
		Name: "badiface",
		Path: "gno.land/r/demo/badiface",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/r/demo/badiface")},
			{Name: "b.gno", Body: "package badiface\nimport \"gno.land/r/demo/vic\"\ntype putter interface{ mut Put(any) }\nfunc F(cur realm) { var p putter = vic.Bag(); p.Put(1) }\n"},
		},
	}
	assert.Contains(t, wgDeploy(st2, badIface), "method Put has incompatible mut/scoped parameter qualifier")

	badBound := &std.MemPackage{
		Type: MPUserProd,
		Name: "badbound",
		Path: "gno.land/r/demo/badbound",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/r/demo/badbound")},
			{Name: "b.gno", Body: "package badbound\nimport \"gno.land/r/demo/vic\"\nfunc F(cur realm) { f := vic.Bag().Put; f(1) }\n"},
		},
	}
	assert.Contains(t, wgDeploy(st2, badBound), "cannot take mut method value Put on read-only")

	goodMut := &std.MemPackage{
		Type: MPUserProd,
		Name: "goodmut",
		Path: "gno.land/r/demo/goodmut",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/r/demo/goodmut")},
			{Name: "g.gno", Body: "package goodmut\nimport \"gno.land/p/demo/bag\"\ntype Box struct{ V int }\nfunc F(cur realm) int { b := bag.New(); b.Put(&Box{V: 9}); p := b.GetMut().(mut *Box); p.V = 12; return p.V }\n"},
		},
	}
	require.Empty(t, wgDeploy(st2, goodMut))
}

// TestInterrealmV3R3_3RefuseDeadMutScopedParams verifies R3-3: escaping RO
// literals cannot carry mut or scoped parameters, nor non-mut interfaces scoped ones,
// while scoped literals and mut interfaces continue to compile and write.
func TestInterrealmV3R3_3RefuseDeadMutScopedParams(t *testing.T) {
	refused := []struct {
		name    string
		src     string
		wantSub string
	}{
		{
			name:    "ro_lit_mut_param",
			src:     "package p\ntype Box struct{ V int }\nfunc F(cur realm) { inc := func(b mut *Box) { b.V++ }; inc(&Box{}); _ = inc }\n",
			wantSub: "read-only func literal cannot take mut or scoped parameter",
		},
		{
			name:    "ro_lit_scoped_param",
			src:     "package p\nfunc F(cur realm) { run := func(cb scoped func()) { cb() }; run(func() {}); _ = run }\n",
			wantSub: "read-only func literal cannot take mut or scoped parameter",
		},
		{
			name:    "non_mut_iface_var_scoped_param",
			src:     "package p\ntype doer interface{ do(f scoped func() scoped func()) }\ntype T struct{}\nfunc (T) do(f scoped func() scoped func()) { f() }\nfunc F(cur realm) { var d doer = T{}; d.do(nil) }\n",
			wantSub: "read-only interface method do cannot take parameter",
		},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			got := runV3Check(t, "gno.land/r/demo/p", tc.src)
			require.NotEmpty(t, got)
			assert.Contains(t, got, tc.wantSub)
		})
	}
	// A plain interface method may take mut data (D7).
	for name, src := range map[string]string{
		"non_mut_iface_var_mut_param": "package p\ntype Box struct{ V int }\ntype doer interface{ do(b mut *Box) }\ntype T struct{}\nfunc (T) do(b mut *Box) { b.V++ }\nfunc F(cur realm) { var d doer = T{}; d.do(&Box{}) }\n",
		"non_mut_iface_param":         "package p\ntype Box struct{ V int }\ntype doer interface{ do(b mut *Box) }\nfunc use(d doer, b mut *Box) { d.do(b) }\n",
		"non_mut_iface_type_assert":   "package p\ntype Box struct{ V int }\nfunc use(x any, b mut *Box) { d := x.(interface{ do(mut *Box) }); d.do(b) }\n",
	} {
		t.Run(name, func(t *testing.T) { require.Empty(t, runV3Check(t, "gno.land/r/demo/p", src)) })
	}

	st := wgNewStore()
	okPkg := &std.MemPackage{
		Type: MPUserProd,
		Name: "okp",
		Path: "gno.land/r/demo/okp",
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/r/demo/okp")},
			{Name: "okp.gno", Body: `package okp

type Box struct{ V int }

var box = &Box{V: 1}

type doer interface{ do(f scoped func()) }

type T struct{}

func (*T) do(f scoped func()) { f() }

func Run(cur realm) int {
	var inc scoped func(b mut *Box) = func(b mut *Box) { b.V += 10 }
	inc(box)
	var d mut doer = &T{}
	d.do(func() { box.V += 5 })
	return box.V
}
`},
		},
	}
	require.Empty(t, wgDeploy(st, okPkg))
	m := NewMachineWithOptions(MachineOptions{PkgPath: "gno.land/r/demo/okp", Store: st})
	defer m.Release()
	x := Call(X("Run"))
	m.MaybeInjectCurForEval(x)
	res := m.Eval(x)
	require.Len(t, res, 1)
	assert.Equal(t, int64(16), res[0].GetInt())
}

// TestInterrealmV3R3_5DeferredCallMutCheck verifies R3-5 on deferred args and receivers.
func TestInterrealmV3R3_5DeferredCallMutCheck(t *testing.T) {
	assert.Contains(t, runV3Check(t, "gno.land/r/demo/p",
		"package p\ntype Box struct{ V int }\nvar box = &Box{}\nfunc bump(b mut *Box) { b.V++ }\nfunc F(cur realm) { f := func() { defer bump(box) }; f(); _ = f }\n"),
		"cannot pass or assign read-only value")
	assert.Contains(t, runV3Check(t, "gno.land/r/demo/p",
		"package p\ntype Box struct{ V int }\nvar box = &Box{}\nfunc (b mut *Box) inc() { b.V++ }\nfunc F(cur realm) { f := func() { defer box.inc() }; f(); _ = f }\n"),
		"cannot call mut method inc on read-only")
	assert.Empty(t, runV3Check(t, "gno.land/r/demo/p",
		"package p\nfunc withScoped(cb scoped func()) { cb() }\nfunc F(cur realm) { var x int; defer withScoped(func() { x = 1 }) }\n"))
	assert.Contains(t, runV3Check(t, "gno.land/r/demo/p",
		"package p\nfunc withScoped(cb scoped func()) { cb() }\nfunc f(cb scoped func()) { defer withScoped(cb) }\n"),
		"defer argument")
	assert.Contains(t, runV3Check(t, "gno.land/r/demo/p",
		"package p\nfunc withScoped(cb scoped func()) { cb() }\nfunc F(cur realm) { defer withScoped(func() { _ = cur }) }\n"),
		"deferred closure capture of cur")
}

// TestInterrealmV3R4_2aScopedBMVRequiresStartKeep: a 0.9 realm method reached
// through a laundered mut interface is not lent a scoped method value at all
// (ADR D5); were it lent one, the startKeep rule in pushFrameCall would still
// run it read-only.
func TestInterrealmV3R4_2aScopedBMVRequiresStartKeep(t *testing.T) {
	st := wgNewStore()
	pkgs := []*std.MemPackage{
		{
			Type: MPUserProd, Name: "f1ifc", Path: "gno.land/p/demo/f1ifc",
			Files: []*std.MemFile{
				{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/p/demo/f1ifc")},
				{Name: "f1ifc.gno", Body: `package f1ifc
type Cb scoped func()
type Hopper interface{ Hop(cb Cb) }
type Box struct{ V int }
type Bag struct{ v mut any }
func NewBag() mut *Bag { return &Bag{} }
func (b mut *Bag) Put(x mut any) { b.v = x }
func (b mut *Bag) GetMut() mut any { return b.v }
func TryMut(b mut *Bag) bool {
	_, ok := b.GetMut().(mut *Box)
	return ok
}
`},
			},
		},
		v3Put9Pkg("gno.land/p/demo/f1ifc"),
		{
			Type: MPUserProd, Name: "f1bridge", Path: "gno.land/r/demo/f1bridge",
			Files: []*std.MemFile{
				{Name: "gnomod.toml", Body: "module = \"gno.land/r/demo/f1bridge\"\ngno = \"0.9\"\n"},
				{Name: "f1bridge.gno", Body: `package f1bridge
import "gno.land/p/demo/f1ifc"
type Impl int
func (Impl) Hop(cb f1ifc.Cb) { cb() }
func New() any { return Impl(0) }
`},
			},
		},
		{
			Type: MPUserProd, Name: "f1ra", Path: "gno.land/r/demo/f1ra",
			Files: []*std.MemFile{
				{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/r/demo/f1ra")},
				{Name: "f1ra.gno", Body: `package f1ra
import (
	"gno.land/p/demo/f1ifc"
	"gno.land/p/demo/f1ifc/put9"
	"gno.land/r/demo/f1bridge"
)
type Hold struct{ bag mut *f1ifc.Bag }
func (h mut *Hold) check() {
	if f1ifc.TryMut(h.bag) {
		panic("F1_LEAKED_WRITABLE_MODE")
	}
}
func Run(cur realm) {
	bag := f1ifc.NewBag()
	bag.Put(&f1ifc.Box{V: 1})
	h := &Hold{bag: bag}
	b := f1ifc.NewBag()
	put9.Put(b, f1bridge.New())
	hp := b.GetMut().(mut f1ifc.Hopper)
	hp.Hop(h.check)
}
`},
			},
		},
	}
	for _, mp := range pkgs {
		require.Empty(t, wgDeploy(st, mp), "deploy %s", mp.Path)
	}
	m := NewMachineWithOptions(MachineOptions{PkgPath: "gno.land/r/demo/f1ra", Store: st})
	defer m.Release()
	x := Call(X("Run"))
	m.MaybeInjectCurForEval(x)
	assert.PanicsWithValue(t,
		UnhandledPanicError{Descriptor: "gno 0.10: gno.land/r/demo/f1bridge.Hop cannot be lent a callback: it is gno 0.9 code or declares that parameter without scoped"},
		func() { m.Eval(x) })
}

// v3Put9Pkg is a gno 0.9 package, which the 0.10 checker does not read: it
// puts any value into a 0.10 Bag, leaving only the run-time guard in the way.
func v3Put9Pkg(bagPath string) *std.MemPackage {
	path := bagPath + "/put9"
	return &std.MemPackage{
		Type: MPUserProd,
		Name: "put9",
		Path: path,
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: "module = \"" + path + "\"\ngno = \"0.9\"\n"},
			{Name: "put9.gno", Body: "package put9\nimport bag \"" + bagPath + "\"\nfunc Put(b *bag.Bag, x any) { b.Put(x) }\n"},
		},
	}
}
