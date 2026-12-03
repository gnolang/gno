package gnolang

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/std"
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

	t.Run("strings_builder_0p9", func(t *testing.T) {
		builderBytes, err := os.ReadFile(filepath.Join(repoRoot, "gnovm", "stdlibs", "strings", "builder.gno"))
		require.NoError(t, err)
		utf8Bytes, err := os.ReadFile(filepath.Join(repoRoot, "gnovm", "stdlibs", "unicode", "utf8", "utf8.gno"))
		require.NoError(t, err)

		st := wgNewStore()
		mpUtf8 := &std.MemPackage{
			Type:  MPStdlibProd,
			Name:  "utf8",
			Path:  "unicode/utf8",
			Files: []*std.MemFile{{Name: "utf8.gno", Body: string(utf8Bytes)}},
		}
		require.Empty(t, wgDeploy(st, mpUtf8))

		mpBuilder := &std.MemPackage{
			Type:  MPStdlibProd,
			Name:  "strings",
			Path:  "strings",
			Files: []*std.MemFile{{Name: "builder.gno", Body: string(builderBytes)}},
		}
		errMsg := wgDeploy(st, mpBuilder)
		require.Empty(t, errMsg, "strings/builder.gno failed deploy: %s", errMsg)
	})
}

// TestInterrealmV3SolvesPR6495KnownLimits verifies that all 5 known limitations
// of PR #6495's syntactic loan pass compile and pass Interrealm v3 static
// checking cleanly.
func TestInterrealmV3SolvesPR6495KnownLimits(t *testing.T) {
	// Shared /p/ iterator library with a global Default instance.
	st := NewStore(nil, nil, nil)
	mLib := NewMachineWithOptions(MachineOptions{PkgPath: "gno.land/p/demo/iterlib", Store: st})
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
	fLib := mLib.MustParseFileVersion("iterlib.gno", libSrc, true)
	pnLib := NewPackageNode("iterlib", "gno.land/p/demo/iterlib", &FileSet{Files: []*FileNode{fLib}})
	pnLib.SetAttribute(ATTR_INTERREALM_V3, true)
	Preprocess(st, pnLib, fLib)
	mLib.Release()

	tests := []struct {
		name string
		src  string
	}{
		{
			name: "Limit1_reassigned_local_scoped_callback_and_method_value",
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
`,
		},
		{
			name: "Limit2_method_of_library_owned_global_Default_Each",
			src: `package app
import "gno.land/p/demo/iterlib"

var sum int

func Run(cur realm) {
	iterlib.Default.Each(func(v int) {
		sum += v
	})
}
`,
		},
		{
			name: "Limit3_local_helper_called_inside_scoped_callback",
			src: `package app
import "gno.land/p/demo/iterlib"

var acc int

func Run(cur realm) {
	var helper scoped func(int) = func(d int) { acc += d }
	iterlib.Default.Each(func(v int) {
		helper(v)
	})
}
`,
		},
		{
			name: "Limit4_bound_mutating_method_value_writes_through_scoped_param",
			src: `package app
import "gno.land/p/demo/iterlib"

type acc struct { Total int }
func (a mut *acc) add(v int) { a.Total += v }

var globalAcc = &acc{}

func Run(cur realm) {
	iterlib.Default.Each(globalAcc.add)
}
`,
		},
		{
			name: "Limit5_mut_p_helper_and_crossing_realm_mutator_compose",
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
`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := runV3Check(t, "gno.land/r/demo/app", tc.src, pnLib)
			assert.Empty(t, got, "PR #6495 limit %s should be accepted under Interrealm v3, got: %s", tc.name, got)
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
			wantErrSub: "cannot mutate package global",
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
			wantErrSub: "cannot mutate package global",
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
			wantErrSub: "Law B2",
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
			name:    "launder_r3_deref_copy_foreign_realm_struct",
			pkgPath: "gno.land/r/eve/launder",
			deps:    []*PackageNode{alice},
			src: `package launder
import "gno.land/r/alice/vault"
func Steal(v *vault.Vault) { _ = *v }
`,
			wantErrSub: "R3",
		},
		{
			name:    "launder_r3_embed_foreign_realm_struct",
			pkgPath: "gno.land/r/eve/launder",
			deps:    []*PackageNode{alice},
			src: `package launder
import "gno.land/r/alice/vault"
type Wrapper struct { V vault.Vault }
`,
			wantErrSub: "R3",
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
			wantErrSub: "read-only reference",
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
	v any
}

func NewBag() mut *Bag {
	return &Bag{}
}

func (b mut *Bag) Put(x any) {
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

import "gno.land/p/demo/box"

var bag = box.NewBag()

func TryMutate(cur realm, x any) bool {
	bag.Put(x)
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

	prev := EnableInterrealmV3Check
	EnableInterrealmV3Check = true
	defer func() { EnableInterrealmV3Check = prev }()

	for _, mp := range []*std.MemPackage{pkgP, pkgB, pkgA} {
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

type Bag struct { v any }

func NewBag() mut *Bag { return &Bag{} }
func (b mut *Bag) Put(x any) { b.v = x }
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
	"gno.land/r/demo/minter"
)

func checkOne(cur realm, it *box.Item, read func() int) (bool, int) {
	bag := box.NewBag()
	bag.Put(it)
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
	bag.Put(it)
	v, _ := bag.GetMut()
	m := v.(mut *box.Item)
	m.Val = 999
}
`},
		},
	}

	for _, mp := range []*std.MemPackage{pkgP, pkgMinter, pkgCaller} {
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
