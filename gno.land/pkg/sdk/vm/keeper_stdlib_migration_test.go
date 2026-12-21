package vm

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/gnolang/gno/gno.land/pkg/gnoland/ugnot"
	"github.com/gnolang/gno/gnovm"
	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/gnovm/stdlibs"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/log"
	authm "github.com/gnolang/gno/tm2/pkg/sdk/auth"
	bankm "github.com/gnolang/gno/tm2/pkg/sdk/bank"
	pm "github.com/gnolang/gno/tm2/pkg/sdk/params"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store"
	storebptree "github.com/gnolang/gno/tm2/pkg/store/bptree"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	"github.com/stretchr/testify/require"
)

// migratedStdlib stands for a stdlib a release adds: a leaf, which no other
// stdlib imports, so a store can hold every stdlib but it.
const migratedStdlib = "encoding/csv"

// storeWithoutStdlib returns a test environment whose store holds every
// stdlib but missing, as genesis on an earlier binary would have written it.
func storeWithoutStdlib(t *testing.T, missing string) testEnv {
	t.Helper()
	env, mcw := setupTestEnvNoStdlibs()
	tx := env.vmk.gnoStore.BeginTransaction(nil, nil, nil, nil)
	for _, lib := range stdlibs.InitOrder() {
		if lib != missing {
			loadStdlibPackage(lib, gnovm.Stdlibs(), tx)
		}
	}
	tx.Write()
	mcw.MultiWrite()
	commit(env)
	return env
}

// commit commits env's store, as a block does: until then, the base store's
// iterators do not see what was written.
func commit(env testEnv) {
	env.ctx.MultiStore().(store.CommitMultiStore).Commit()
}

// boot starts a keeper on env's store, as a node restarting on a new binary
// does, and returns it with a function that writes what the boot changed and
// commits it.
func boot(env testEnv, fsys fs.FS, upgrade bool) (*VMKeeper, func()) {
	vmk := NewVMKeeper(env.vmk.baseKey, env.vmk.iavlKey, env.acck, env.bankk, env.prmk)
	vmk.SetStdlibs(fsys, upgrade)
	mcw := env.ctx.MultiStore().MultiCacheWrap()
	vmk.Initialize(log.NewNoopLogger(), mcw)
	return vmk, func() { mcw.MultiWrite(); commit(env) }
}

// A node booting at a versioned halt on a binary that lists a stdlib its store
// never held (a chain upgraded in place) adds it, realms can then import it,
// and a later boot finds nothing to do.
func TestInitializeAddsMissingStdlib(t *testing.T) {
	env := storeWithoutStdlib(t, migratedStdlib)
	require.Nil(t, env.vmk.gnoStore.GetMemPackage(migratedStdlib))

	vmk, write := boot(env, gnovm.Stdlibs(), true)
	write()
	require.NotNil(t, vmk.gnoStore.GetMemPackage(migratedStdlib))

	// A realm importing it deploys and runs.
	ctx := vmk.MakeGnoTransactionStore(env.ctx)
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, addr))
	env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(10_000_000)))
	const pkgPath = "gno.land/r/test/csvuser"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gno.GenGnoModLatest(pkgPath)},
		{Name: "x.gno", Body: `package csvuser

import (
	"encoding/csv"
	"strings"
)

func Fields() int {
	records, _ := csv.NewReader(strings.NewReader("a,b,c")).ReadAll()
	return len(records[0])
}
`},
	}
	require.NoError(t, vmk.AddPackage(ctx, NewMsgAddPackage(addr, pkgPath, files)))
	vmk.CommitGnoTransactionStore(ctx)
	res, err := vmk.QueryEval(env.ctx, pkgPath, "Fields()")
	require.NoError(t, err)
	require.Contains(t, res, "3")

	// A later boot, at no halt, finds the stdlib stored and changes nothing.
	require.NotPanics(t, func() { boot(env, gnovm.Stdlibs(), false) })
}

// Outside a versioned halt the keeper refuses a store that lacks a stdlib,
// naming it, instead of writing it at whatever height the node happens to
// boot.
func TestInitializeRefusesMigrationOutsideHalt(t *testing.T) {
	env := storeWithoutStdlib(t, migratedStdlib)
	require.PanicsWithError(t,
		`stdlib "encoding/csv" in the store differs from this binary's; `+
			`it can only be brought in line by booting at a governance halt that names a version`,
		func() { boot(env, gnovm.Stdlibs(), false) })
}

// A stdlib whose stored files differ from the binary's other than by added
// files is refused: an edit moves the source locations stored function values
// resolve their bodies by.
func TestInitializeRefusesChangedStdlib(t *testing.T) {
	env := storeWithoutStdlib(t, "")
	changed := copyFS(t, gnovm.Stdlibs())
	f := changed["strings/builder.gno"]
	changed["strings/builder.gno"] = &fstest.MapFile{Data: append(append([]byte{}, f.Data...), "\n// changed\n"...)}
	require.PanicsWithError(t,
		`stdlib "strings" in the store differs from this binary's: file "builder.gno" was changed; `+
			`only adding files to an existing stdlib is supported`,
		func() { boot(env, changed, true) })
}

// An added file may not declare a method on a stored type: the stored type
// would not gain it, so the VM would refuse calls go/types accepts.
func TestInitializeRefusesMethodOnStoredType(t *testing.T) {
	env := storeWithoutStdlib(t, "")
	upgraded := copyFS(t, gnovm.Stdlibs())
	upgraded["strings/aaa_extension.gno"] = &fstest.MapFile{Data: []byte(`package strings

func (b *Builder) Twice() int { return 2 * b.Len() }
`)}
	require.PanicsWithValue(t,
		`extending package "strings": file "aaa_extension.gno" declares method Twice on a type it does not declare; `+
			`an extension cannot add methods to an existing type`,
		func() { boot(env, upgraded, true) })
}

// Files other than .gno never run, so a release that edits, adds or removes
// one stops no node, at a halt or outside one, and writes nothing.
func TestInitializeIgnoresNonGnoFiles(t *testing.T) {
	env := storeWithoutStdlib(t, "")
	upgraded := copyFS(t, gnovm.Stdlibs())
	f := upgraded["errors/README.md"]
	upgraded["errors/README.md"] = &fstest.MapFile{Data: append(append([]byte{}, f.Data...), "\nA docs fix.\n"...)}
	upgraded["strings/README.md"] = &fstest.MapFile{Data: []byte("# strings\n")}
	delete(upgraded, "unicode/README.md")
	for _, upgrade := range []bool{false, true} {
		vmk, _ := boot(env, upgraded, upgrade)
		require.Equal(t, string(f.Data), vmk.gnoStore.GetMemFile("errors", "README.md").Body, "upgrade=%v", upgrade)
	}
}

// An added file may not import a package stored after the one it extends:
// boot preprocesses packages in that order and the extended package keeps its
// place, so the next boot would reach the import before building its package.
func TestInitializeRefusesImportOfLaterPackage(t *testing.T) {
	env := storeWithoutStdlib(t, "")
	upgraded := copyFS(t, gnovm.Stdlibs())
	upgraded["strings/ext.gno"] = &fstest.MapFile{Data: []byte(`package strings

import "math/bits"

func Ext() int { return bits.Len(8) }
`)}
	require.PanicsWithValue(t,
		`extending package "strings": file "ext.gno" imports "math/bits", which is stored after it; `+
			`an extension can only import packages stored before the one it extends`,
		func() { boot(env, upgraded, true) })
}

// A stdlib extended with a new file keeps every existing object and name: a
// realm's stored reference into it still resolves, new code sees the added
// declarations, and both survive a further reboot, although the added file
// sorts before every stored one.
func TestInitializeExtendsStdlib(t *testing.T) {
	env := storeWithoutStdlib(t, "")
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	deploy := func(vmk *VMKeeper, pkgPath, body string) {
		t.Helper()
		ctx := vmk.MakeGnoTransactionStore(env.ctx)
		if env.acck.GetAccount(ctx, addr) == nil {
			env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, addr))
			env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(100_000_000)))
		}
		files := []*std.MemFile{
			{Name: "gnomod.toml", Body: gno.GenGnoModLatest(pkgPath)},
			{Name: "x.gno", Body: body},
		}
		require.NoError(t, vmk.AddPackage(ctx, NewMsgAddPackage(addr, pkgPath, files)))
		vmk.CommitGnoTransactionStore(ctx)
	}
	eval := func(vmk *VMKeeper, pkgPath, expr string) string {
		t.Helper()
		res, err := vmk.QueryEval(env.ctx, pkgPath, expr)
		require.NoError(t, err)
		return res
	}

	// Before the upgrade, a realm stores a reference to a strings function.
	vmk, write := boot(env, gnovm.Stdlibs(), false)
	deploy(vmk, "gno.land/r/test/holder", `package holder

import "strings"

var Up = strings.ToUpper

func Call() string { return Up("abc") + strings.Repeat("-", 2) }
`)
	write()
	require.Contains(t, eval(vmk, "gno.land/r/test/holder", "Call()"), `"ABC--"`)

	// The upgrade adds a file that sorts before every stored one.
	upgraded := copyFS(t, gnovm.Stdlibs())
	upgraded["strings/aaa_extension.gno"] = &fstest.MapFile{Data: []byte(`package strings

import "unicode/utf8" // stored before strings, which already imports it

var ExtraVar = Repeat("x", utf8.RuneLen('é')+1)

func Extra() string { return "extra:" + ExtraVar }

type Pair struct{ A, B string }

func (p Pair) Join() string { return p.A + p.B }
`)}
	before := vmk.gnoStore.GetPackageRealm("strings").Time
	vmk, write = boot(env, upgraded, true)
	write()
	require.Equal(t, []string{"aaa_extension.gno"}, vmk.gnoStore.GetPackageExtension("strings"))
	require.Greater(t, vmk.gnoStore.GetPackageRealm("strings").Time, before, "new objects numbered after the existing ones")
	require.Contains(t, eval(vmk, "gno.land/r/test/holder", "Call()"), `"ABC--"`, "stored reference after the extension")
	deploy(vmk, "gno.land/r/test/extuser", `package extuser

import "strings"

func Both() string { return strings.Extra() + strings.ToUpper("y") + strings.Pair{"p", "q"}.Join() }
`)
	require.Contains(t, eval(vmk, "gno.land/r/test/extuser", "Both()"), `"extra:xxxYpq"`)

	// A further boot, at no halt, finds nothing to do and keeps the layout.
	vmk, _ = boot(env, upgraded, false)
	require.Contains(t, eval(vmk, "gno.land/r/test/holder", "Call()"), `"ABC--"`, "stored reference after a reboot")
	require.Contains(t, eval(vmk, "gno.land/r/test/extuser", "Both()"), `"extra:xxxYpq"`, "new code after a reboot")
}

// A node that stops after the halt boot's migration, before the next block
// commits, finds on disk the state before the migration and makes it again:
// the plain store's writes wait in the collector for the commit that writes
// the bptree's. The app keeps it so by not holding commits at that boot
// (TestAppRefusesDeferringAtUpgradeHalt): holding first writes the collector.
func TestInitializeRemigratesAfterRestartBeforeCommit(t *testing.T) {
	db := memdb.NewMemDB()
	baseKey := store.NewStoreKey("baseCapKey")
	iavlKey := store.NewStoreKey("iavlCapKey")
	open := func() store.CommitMultiStore {
		cms := store.NewCommitMultiStore(db)
		cms.MountStoreWithDB(baseKey, dbadapter.StoreConstructor, db)
		cms.MountStoreWithDB(iavlKey, storebptree.FastStoreConstructor, db)
		require.NoError(t, cms.LoadLatestVersion())
		return cms
	}
	prmk := pm.NewParamsKeeper(iavlKey)
	acck := authm.NewAccountKeeper(iavlKey, prmk.ForModule(authm.ModuleName), std.ProtoBaseAccount, std.ProtoBaseSessionAccount)
	bankk := bankm.NewBankKeeper(acck, prmk.ForModule(bankm.ModuleName), iavlKey, []string{"ugnot"})
	boot := func(cms store.CommitMultiStore, fsys fs.FS, upgrade bool) *VMKeeper {
		vmk := NewVMKeeper(baseKey, iavlKey, acck, bankk, prmk)
		vmk.SetStdlibs(fsys, upgrade)
		mcw := cms.MultiCacheWrap()
		vmk.Initialize(log.NewNoopLogger(), mcw)
		mcw.MultiWrite() // as NewAppWithOptions does
		return vmk
	}

	// Genesis on the old binary, missing a stdlib.
	cms := open()
	vmk := NewVMKeeper(baseKey, iavlKey, acck, bankk, prmk)
	mcw := cms.MultiCacheWrap()
	vmk.Initialize(log.NewNoopLogger(), mcw)
	tx := vmk.gnoStore.BeginTransaction(nil, nil, nil, nil)
	for _, lib := range stdlibs.InitOrder() {
		if lib != migratedStdlib {
			loadStdlibPackage(lib, gnovm.Stdlibs(), tx)
		}
	}
	tx.Write()
	mcw.MultiWrite()
	cms.Commit()

	// The release adds that stdlib and extends strings.
	upgraded := copyFS(t, gnovm.Stdlibs())
	upgraded["strings/ext.gno"] = &fstest.MapFile{Data: []byte("package strings\n\nfunc Ext() string { return \"ext\" }\n")}
	boot(open(), upgraded, true)

	// Restart before the next commit: the halt boot again, on what the disk
	// holds, which completes, and a later boot finds nothing to do.
	cms = open()
	require.NotPanics(t, func() { boot(cms, upgraded, true) })
	cms.Commit()
	vmk = boot(open(), upgraded, false)
	require.Equal(t, []string{"ext.gno"}, vmk.gnoStore.GetPackageExtension("strings"))
	require.NotNil(t, vmk.gnoStore.GetMemPackage(migratedStdlib))
}

// copyFS returns a writable copy of fsys.
func copyFS(t *testing.T, fsys fs.FS) fstest.MapFS {
	t.Helper()
	out := fstest.MapFS{}
	require.NoError(t, fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(fsys, path)
		out[path] = &fstest.MapFile{Data: data}
		return err
	}))
	return out
}
