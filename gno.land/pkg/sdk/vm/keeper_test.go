package vm

// TODO: move most of the logic in ROOT/gno.land/...

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/gno.land/pkg/gnoland/ugnot"
	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/gnovm/pkg/gnomod"
	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	rpcconfig "github.com/gnolang/gno/tm2/pkg/bft/rpc/config"
	bft "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	tmerrors "github.com/gnolang/gno/tm2/pkg/errors"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/sdk/auth"
	bankm "github.com/gnolang/gno/tm2/pkg/sdk/bank"
	tu "github.com/gnolang/gno/tm2/pkg/sdk/testutils"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	"github.com/gnolang/gno/tm2/pkg/store/types"
)

var (
	initialBalance = std.MustParseCoins(ugnot.ValueString(20_000_000))
	coinsToSend    = std.MustParseCoins(ugnot.ValueString(1_000_000))
)

func TestVMKeeperAddPackage(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create test package.
	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{
			Name: "test.gno",
			Body: `package test

func Echo(cur realm) string {
	return "hello world"
}`,
		},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	assert.Nil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))

	err := env.vmk.AddPackage(ctx, msg1)

	assert.NoError(t, err)
	assert.NotNil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))

	err = env.vmk.AddPackage(ctx, msg1)

	assert.Error(t, err)
	assert.True(t, errors.Is(err, PkgExistError{}))

	// added package is formatted
	store := env.vmk.getGnoTransactionStore(ctx)
	memFile := store.GetMemFile("gno.land/r/test", "test.gno")
	assert.NotNil(t, memFile)
	expected := `package test

func Echo(cur realm) string {
	return "hello world"
}`
	assert.Equal(t, expected, memFile.Body)
}

func TestVMKeeperAddPackage_InvalidDomain(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create test package.
	const pkgPath = "anotherdomain.land/r/test"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{
			Name: "test.gno",
			Body: `package test
func Echo(cur realm) string {
	return "hello world"
}`,
		},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	assert.Nil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))

	err := env.vmk.AddPackage(ctx, msg1)

	assert.Error(t, err, ErrInvalidPkgPath("invalid domain: anotherdomain.land/r/test"))
	assert.Nil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))

	err = env.vmk.AddPackage(ctx, msg1)
	assert.Error(t, err, ErrInvalidPkgPath("invalid domain: anotherdomain.land/r/test"))

	// added package is formatted
	store := env.vmk.getGnoTransactionStore(ctx)
	memFile := store.GetMemFile("gno.land/r/test", "test.gno")
	assert.Nil(t, memFile)
}

// A package with no production .gno files (only _test.gno / _filetest.gno)
// must be rejected: the storage split writes no prod blob for it, so a
// restarted node would rebuild no PackageNode while a non-restarted node
// still holds the deploy-time node in RAM (divergent call gas).
func TestVMKeeperAddPackage_NoProdFiles(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)

	const pkgPath = "gno.land/r/testonly"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{
			Name: "testonly_test.gno",
			Body: `package testonly
import "testing"
func TestNothing(t *testing.T) {}`,
		},
	}

	err := env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, pkgPath, files))

	require.Error(t, err)
	assert.Equal(t, InvalidPackageError{}, tmerrors.Cause(err))
	assert.Nil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))
	assert.Nil(t, env.vmk.getGnoTransactionStore(ctx).GetMemPackageAll(pkgPath))
}

// A package var initializer that panics fails the tx with the runtime error
// as its abci.Error. That error is hashed into LastResultsHash, so changing it
// is state-breaking: before #6129 the same tx committed
// "<error: runtime.errorString>".
func TestVMKeeperAddPackage_VarInitPanicError(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)

	const pkgPath = "gno.land/r/initpanic"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{
			Name: "initpanic.gno",
			Body: `package initpanic

var (
	a = ""
	A = a[0]
)`,
		},
	}

	err := env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, pkgPath, files))

	require.Error(t, err)
	assert.Equal(t,
		abci.StringError("runtime error: index out of range [0] with length 0"),
		sdk.ABCIError(err))
	assert.Nil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))
}

// Structural companion to addpkg_import_testdep_gas.txtar: importing a
// dependency that carries a _test.gno file must cost exactly the same gas as
// importing one without, because the storage split keeps a dep's test bytes
// in the #allbutprod sibling, which import-time type-checking never decodes.
// The txtar pins two equal literals (which a bulk gas re-pin could silently
// de-equalize); this asserts the equality itself.
func TestVMKeeperAddPackage_ImportTestDepGasEqual(t *testing.T) {
	env := setupTestEnv()

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	{
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
		acc := env.acck.NewAccountWithAddress(ctx, addr)
		env.acck.SetAccount(ctx, acc)
		env.bankk.SetCoins(ctx, addr, initialBalance)
		env.vmk.CommitGnoTransactionStore(ctx)
	}

	// deploy runs msg in its own tx store with a fresh gas meter and
	// returns the gas the deploy consumed.
	deploy := func(pkgPath, libName, libBody string, extra ...*std.MemFile) int64 {
		t.Helper()
		files := append([]*std.MemFile{
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
			{Name: libName, Body: libBody},
		}, extra...)
		gm := types.NewInfiniteGasMeter()
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(gm))
		require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, pkgPath, files)))
		env.vmk.CommitGnoTransactionStore(ctx)
		return gm.GasConsumed()
	}

	// depa and depb have byte-identical production code (a<->b only); depb
	// additionally carries a _test.gno.
	deploy("gno.land/p/demo/depa", "lib.gno",
		"package depa\n\nfunc Hi() string { return \"hi\" }\n")
	deploy("gno.land/p/demo/depb", "lib.gno",
		"package depb\n\nfunc Hi() string { return \"hi\" }\n",
		&std.MemFile{Name: "lib_test.gno", Body: `package depb

// Test-only bytes: under the prod/test storage split these live in the
// pkg:<path>#allbutprod sibling and must not affect importer gas.
// pad: 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789
// pad: 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789
func testPad() string { return Hi() }
`})

	// usea and useb are byte-identical apart from a<->b.
	useaGas := deploy("gno.land/p/demo/usea", "lib.gno",
		"package usea\n\nimport \"gno.land/p/demo/depa\"\n\nfunc Use() string { return depa.Hi() }\n")
	usebGas := deploy("gno.land/p/demo/useb", "lib.gno",
		"package useb\n\nimport \"gno.land/p/demo/depb\"\n\nfunc Use() string { return depb.Hi() }\n")

	assert.Equal(t, useaGas, usebGas,
		"importing a dep with test files must cost the same as importing one without")
}

func TestVMKeeperAddPackage_DraftPackage(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create test package.
	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{
			Name: "gnomod.toml",
			Body: `module = "gno.land/r/test"
gno = "0.9"
draft = true`,
		},
		{
			Name: "test.gno",
			Body: `package test

func Echo(cur realm) string {
	return "hello world"
}`,
		},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	assert.Nil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))

	err := env.vmk.AddPackage(ctx, msg1)

	assert.Error(t, err, ErrInvalidPackage("draft packages can only be deployed at genesis time"))
	assert.Nil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))
}

func TestVMKeeperAddPackage_ImportDraft(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// create a valid draft pkg at genesis
	ctx = ctx.WithBlockHeader(&bft.Header{ChainID: "test-chain-id", Height: 0})
	// Create test package.
	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{
			Name: "gnomod.toml",
			Body: `module = "gno.land/r/test"
gno = "0.9"
draft = true`,
		},
		{
			Name: "test.gno",
			Body: `package test

func Echo(cur realm) string {
	return "hello world"
}`,
		},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg1)

	assert.NoError(t, err)
	assert.NotNil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))

	// Try to import the draft package.
	const pkgPath2 = "gno.land/r/test2"
	files2 := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath2)},
		{
			Name: "test2.gno",
			Body: `package test2

import "gno.land/r/test"

func Echo(cur realm) string {
	return test.Echo(cross(cur))
}`,
		},
	}

	ctx = ctx.WithBlockHeader(&bft.Header{ChainID: "test-chain-id", Height: 42})
	msg2 := NewMsgAddPackage(addr, pkgPath2, files2)
	err = env.vmk.AddPackage(ctx, msg2)
	assert.Error(t, err, ErrTypeCheck(gnolang.ImportDraftError{PkgPath: pkgPath}))

	ctx = ctx.WithBlockHeader(&bft.Header{ChainID: "test-chain-id", Height: 0})
	err = env.vmk.AddPackage(ctx, msg2)
	assert.NoError(t, err)
}

func TestVMKeeperAddPackage_PrivatePackage(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create test package.
	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{
			Name: "gnomod.toml",
			Body: `module = "gno.land/r/test"
gno = "0.9"
private = true`,
		},
		{
			Name: "test.gno",
			Body: `package test

func Echo(cur realm) string {
	return "hello world"
}`,
		},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	assert.Nil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)
}

func TestVMKeeperAddPackage_UpdatePrivatePackage(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create private test package.
	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{
			Name: "gnomod.toml",
			Body: `module = "gno.land/r/test"
gno = "0.9"
private = true`,
		},
		{
			Name: "test.gno",
			Body: `package test

func Echo(cur realm) string {
	return "hello world"
}`,
		},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	assert.Nil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	// Re-upload the same private package with updated content.
	files2 := []*std.MemFile{
		{
			Name: "gnomod.toml",
			Body: `module = "gno.land/r/test"
gno = "0.9"
private = true`,
		},
		{
			Name: "test.gno",
			Body: `package test

func Echo(cur realm) string {
	return "hello updated world"
}`,
		},
	}

	msg2 := NewMsgAddPackage(addr, pkgPath, files2)
	err = env.vmk.AddPackage(ctx, msg2)
	assert.NoError(t, err)

	// Verify the package was updated with the new content.
	store := env.vmk.getGnoTransactionStore(ctx)
	memFile := store.GetMemFile(pkgPath, "test.gno")
	assert.NotNil(t, memFile)
	expected := `package test

func Echo(cur realm) string {
	return "hello updated world"
}`
	assert.Equal(t, expected, memFile.Body)
}

func TestVMKeeperAddPackage_ImportPrivate(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create test package 1.
	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{
			Name: "gnomod.toml",
			Body: `module = "gno.land/r/test"
gno = "0.9"
private = true`,
		},
		{
			Name: "test.gno",
			Body: `package test

func Echo(cur realm) string {
	return "hello world"
}`,
		},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	assert.Nil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	const pkgPath2 = "gno.land/r/test2"
	files2 := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath2)},
		{
			Name: "test2.gno",
			Body: `package test2

import "gno.land/r/test"

func Echo(cur realm) string {
	return test.Echo(cross(cur))
}`,
		},
	}

	msg2 := NewMsgAddPackage(addr, pkgPath2, files2)
	err = env.vmk.AddPackage(ctx, msg2)
	assert.Error(t, err, ErrTypeCheck(gnolang.ImportPrivateError{PkgPath: pkgPath}))
}

func TestVMKeeperAddPackage_ChangePublicToPrivate(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{
			Name: "test.gno",
			Body: `package test

func Echo(cur realm) string {
	return "hello world"
}`,
		},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	assert.Nil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	// Try to upload a private version of the same package.
	files2 := []*std.MemFile{
		{
			Name: "gnomod.toml",
			Body: `module = "gno.land/r/test"
gno = "0.9"
private = true`,
		},
		{
			Name: "test.gno",
			Body: `package test

func Echo(cur realm) string {
	return "hello private world"
}`,
		},
	}

	msg2 := NewMsgAddPackage(addr, pkgPath, files2)
	err = env.vmk.AddPackage(ctx, msg2)
	assert.Error(t, err, ErrInvalidPackage(""))
}

func TestVMKeeperAddPackage_ChangePrivateToPublic(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create a private test package first.
	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{
			Name: "gnomod.toml",
			Body: `module = "gno.land/r/test"
gno = "0.9"
private = true`,
		},
		{
			Name: "test.gno",
			Body: `package test

func Echo(cur realm) string {
	return "hello private world"
}`,
		},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	assert.Nil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	// Try to upload a public version of the same package.
	files2 := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{
			Name: "test.gno",
			Body: `package test

func Echo(cur realm) string {
	return "hello public world"
}`,
		},
	}

	msg2 := NewMsgAddPackage(addr, pkgPath, files2)
	err = env.vmk.AddPackage(ctx, msg2)
	assert.Error(t, err, ErrInvalidPackage(""))
}

// Sending total send amount succeeds.
func TestVMKeeperOriginSend1(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create test package.
	const pkgPath = "gno.land/r/test"
	pkgAddr := gnolang.DerivePkgCryptoAddr(pkgPath)
	storageDepositAddr := gnolang.DeriveStorageDepositCryptoAddr(pkgPath)
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "init.gno", Body: `
package test

import (
	"chain/banker"
	"chain/runtime/unsafe"
)

func init() {
}

func Echo(cur realm, msg string) string {
	addr := unsafe.OriginCaller()
	pkgAddr := unsafe.CurrentRealm().Address()
	send := unsafe.OriginSend()
	banker := banker.NewBanker(banker.BankerTypeOriginSend, cur)
	banker.SendCoins(pkgAddr, addr, send) // send back
	return "echo:"+msg
}`},
	}
	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	// Reconcile the account balance
	userAcctBalance := env.bankk.GetCoins(ctx, addr)
	pkgStorageDeposit := env.bankk.GetCoins(ctx, storageDepositAddr)
	assert.True(t, userAcctBalance.Add(pkgStorageDeposit).IsEqual(initialBalance))
	ctx = ctx.WithEventLogger(sdk.NewEventLogger())

	// Run Echo function.
	msg2 := NewMsgCall(addr, coinsToSend, pkgPath, "Echo", []string{"hello world"})
	res, err := env.vmk.Call(ctx, msg2)
	assert.NoError(t, err)
	assert.Equal(t, `("echo:hello world" string)`+"\n\n", res)

	// The Echo() function sends the user back the original sent amount.
	pkgBalance := env.bankk.GetCoins(ctx, pkgAddr)
	assert.True(t, pkgBalance.IsZero())
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(userAcctBalance))
	require.Equal(t, []sdk.Event{
		bankm.TransferEvent{From: addr.String(), To: pkgAddr.String(), Coins: coinsToSend},
		bankm.TransferEvent{From: pkgAddr.String(), To: addr.String(), Coins: coinsToSend},
	}, ctx.EventLogger().Events())
}

// Sending too much fails
func TestVMKeeperOriginSend2(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create test package.
	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "init.gno", Body: `
package test

import (
	"chain/banker"
	"chain/runtime/unsafe"
)

var admin address

func init() {
     admin = unsafe.OriginCaller()
}

func Echo(cur realm, msg string) string {
	addr := unsafe.OriginCaller()
	pkgAddr := unsafe.CurrentRealm().Address()
	send := unsafe.OriginSend()
	banker := banker.NewBanker(banker.BankerTypeOriginSend, cur)
	banker.SendCoins(pkgAddr, addr, send) // send back
	return "echo:"+msg
}

func GetAdmin(cur realm) string {
	return admin.String()
}
`},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	// Run Echo function.
	coins := std.MustParseCoins(ugnot.ValueString(21000000))
	msg2 := NewMsgCall(addr, coins, pkgPath, "Echo", []string{"hello world"})
	res, err := env.vmk.Call(ctx, msg2)
	assert.Error(t, err)
	assert.Equal(t, "", res)
	assert.True(t, strings.Contains(err.Error(), "insufficient coins error"))
}

// Sending more than tx send fails.
func TestVMKeeperOriginSend3(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create test package.
	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "init.gno", Body: `
package test

import (
	"chain"
	"chain/banker"
	"chain/runtime/unsafe"
)

func init() {
}

func Echo(cur realm, msg string) string {
	addr := unsafe.OriginCaller()
	pkgAddr := unsafe.CurrentRealm().Address()
	send := chain.Coins{{"ugnot", 10000000}}
	banker := banker.NewBanker(banker.BankerTypeOriginSend, cur)
	banker.SendCoins(pkgAddr, addr, send) // send back
	return "echo:"+msg
}`},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	// Run Echo function.
	coins := std.MustParseCoins(ugnot.ValueString(9000000))
	msg2 := NewMsgCall(addr, coins, pkgPath, "Echo", []string{"hello world"})
	// XXX change this into an error and make sure error message is descriptive.
	_, err = env.vmk.Call(ctx, msg2)
	assert.Error(t, err)
}

// Sending realm package coins succeeds.
func TestVMKeeperRealmSend1(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)

	const pkgPath = "gno.land/r/test"
	pkgAddr := gnolang.DerivePkgCryptoAddr(pkgPath)
	storageDepositAddr := gnolang.DeriveStorageDepositCryptoAddr(pkgPath)
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "init.gno", Body: `
package test

import (
	"chain"
	"chain/banker"
	"chain/runtime/unsafe"
)

func init() {
}

func Echo(cur realm, msg string) string {
	addr := unsafe.OriginCaller()
	pkgAddr := unsafe.CurrentRealm().Address()
	_ = unsafe.OriginSend() // acknowledge the envelope; MsgCall rejects unobserved sends
	send := chain.Coins{{"ugnot", 1000000}}
	banker_ := banker.NewBanker(banker.BankerTypeRealmSend, cur)
	banker_.SendCoins(pkgAddr, addr, send) // send back
	return "echo:" + msg
}`},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	// Run Echo function.
	msg2 := NewMsgCall(addr, coinsToSend, pkgPath, "Echo", []string{"hello world"})
	res, err := env.vmk.Call(ctx, msg2)
	assert.NoError(t, err)
	assert.Equal(t, `("echo:hello world" string)`+"\n\n", res)
	// Reconcile the account balance
	userAcctBalance := env.bankk.GetCoins(ctx, addr)
	pkgStorageDeposit := env.bankk.GetCoins(ctx, storageDepositAddr)
	pkgBalance := env.bankk.GetCoins(ctx, pkgAddr)
	assert.True(t, pkgBalance.IsZero())
	assert.True(t, initialBalance.Sub(pkgStorageDeposit).IsEqual(userAcctBalance))
}

// Sending too much realm package coins fails.
func TestVMKeeperRealmSend2(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "init.gno", Body: `
package test

import (
	"chain"
	"chain/banker"
	"chain/runtime/unsafe"
)

func init() {
}

func Echo(cur realm, msg string) string {
	addr := unsafe.OriginCaller()
	pkgAddr := unsafe.CurrentRealm().Address()
	send := chain.Coins{{"ugnot", 10000000}}
	banker_ := banker.NewBanker(banker.BankerTypeRealmSend, cur)
	banker_.SendCoins(pkgAddr, addr, send) // send back
	return "echo:" + msg
}`},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	// Run Echo function.
	coins := std.MustParseCoins(ugnot.ValueString(9000000))
	msg2 := NewMsgCall(addr, coins, pkgPath, "Echo", []string{"hello world"})
	// XXX change this into an error and make sure error message is descriptive.
	_, err = env.vmk.Call(ctx, msg2)
	assert.Error(t, err)
}

// Using x/params from a realm.
func TestVMKeeperParams(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	// env.prmk.
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	const pkgPath = "gno.land/r/myuser/myrealm"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "init.gno", Body: `
package myrealm

import "chain/params"

func init() {
	params.SetString("foo.string", "foo1")
}

func Do(cur realm) string {
	params.SetInt64("bar.int64", int64(1337))
	params.SetString("foo.string", "foo2") // override init

	return "XXX" // return std.GetConfig("gno.land/r/test.foo"), if we want to expose std.GetConfig, maybe as a std.TestGetConfig
}`},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	// Run Do function. No send-envelope: Do only writes params and has no
	// notion of payment, and MsgCall rejects an envelope no code reads.
	// This test asserts nothing about balances, so the send was incidental.
	msg2 := NewMsgCall(addr, nil, pkgPath, "Do", []string{})

	res, err := env.vmk.Call(ctx, msg2)
	assert.NoError(t, err)
	_ = res
	expected := fmt.Sprintf("(\"%s\" string)\n\n", "XXX") // XXX: return something more useful
	assert.Equal(t, expected, res)

	var foo string
	var bar int64
	env.vmk.prmk.GetString(ctx, "vm:gno.land/r/myuser/myrealm:foo.string", &foo)
	env.vmk.prmk.GetInt64(ctx, "vm:gno.land/r/myuser/myrealm:bar.int64", &bar)
	assert.Equal(t, "foo2", foo)
	assert.Equal(t, int64(1337), bar)
}

// Assign admin as OriginCaller on deploying the package.
func TestVMKeeperOriginCallerInit(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "init.gno", Body: `
package test

import (
	"chain/banker"
	"chain/runtime/unsafe"
)

var admin address

func init() {
	admin = unsafe.OriginCaller()
}

func Echo(cur realm, msg string) string {
	addr := unsafe.OriginCaller()
	pkgAddr := unsafe.CurrentRealm().Address()
	send := unsafe.OriginSend()
	banker_ := banker.NewBanker(banker.BankerTypeOriginSend, cur)
	banker_.SendCoins(pkgAddr, addr, send) // send back
	return "echo:" + msg
}

func GetAdmin(cur realm) string { // XXX: remove crossing call ?
	return admin.String()
}

`},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	// Run GetAdmin()
	coins := std.MustParseCoins("")
	msg2 := NewMsgCall(addr, coins, pkgPath, "GetAdmin", []string{})
	res, err := env.vmk.Call(ctx, msg2)
	addrString := fmt.Sprintf("(\"%s\" string)\n\n", addr.String())
	assert.NoError(t, err)
	assert.Equal(t, addrString, res)
}

// Call Run without imports, without variables.
func TestVMKeeperRunSimple(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)

	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "script.gno", Body: `
package main

func main() {
	println("hello world!")
}
`},
	}

	coins := std.MustParseCoins("")
	msg2 := NewMsgRun(addr, coins, files)
	res, err := env.vmk.Run(ctx, msg2)
	assert.NoError(t, err)
	assert.Equal(t, "hello world!\n", res)
	commitAndAssertRunNodesDropped(t, env, ctx, msg2.Package.Path)

	addr2 := crypto.AddressFromPreimage([]byte("addr2"))
	env.acck.SetAccount(env.ctx, env.acck.NewAccountWithAddress(env.ctx, addr2))
	body := files[1].Body
	for _, tc := range []struct {
		caller crypto.Address
		file   std.MemFile
	}{
		{addr, std.MemFile{Name: "script.gno", Body: body}},
		{addr, std.MemFile{Name: "script.gno", Body: "\n\n" + body}},
		{addr, std.MemFile{Name: "other.gno", Body: body}},
		{addr2, std.MemFile{Name: "script.gno", Body: body}},
	} {
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
		msg := NewMsgRun(tc.caller, coins, []*std.MemFile{&tc.file})
		res, err := env.vmk.Run(ctx, msg)
		require.NoError(t, err)
		assert.Equal(t, "hello world!\n", res)
		commitAndAssertRunNodesDropped(t, env, ctx, msg.Package.Path)
	}
}

// A run script keeps its gnomod.toml gno version: 0.9 code may name a
// variable mut, and 0.10 code runs under the 0.10 rules it was checked with.
func TestVMKeeperRunGnoVersion(t *testing.T) {
	env := setupTestEnv()
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	env.acck.SetAccount(env.ctx, env.acck.NewAccountWithAddress(env.ctx, addr))
	const pkgPath = "gno.land/r/test"
	for _, tc := range []struct {
		name, mod, body, want, wantErr string
	}{
		{"0.9", gnolang.GenGnoModLatest(pkgPath), `package main

func main() {
	mut := 1
	println(mut)
}
`, "1\n", ""},
		{"0.10", gnolang.GenGnoModV3(pkgPath), `package main

func bump(p mut *int) { *p = 42 }

func apply(f scoped func()) { f() }

func main() {
	x := 1
	bump(&x)
	apply(func() { x++ })
	println(x)
}
`, "43\n", ""},
		{"0.10 write through plain pointer", gnolang.GenGnoModV3(pkgPath), `package main

func set(p *int) { *p = 99 }

func main() {
	x := 1
	set(&x)
	println(x)
}
`, "", "read-only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
			msg := NewMsgRun(addr, std.Coins{}, []*std.MemFile{
				{Name: "gnomod.toml", Body: tc.mod},
				{Name: "script.gno", Body: tc.body},
			})
			res, err := env.vmk.Run(ctx, msg)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, res)
		})
	}
}

// Ephemeral (/e/) run realms cannot mint sub-realm identities.
func TestVMKeeperRunSubEphemeral(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)

	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "script.gno", Body: `
package main

func main(cur realm) {
	cur.Sub("vault")
}
`},
	}

	coins := std.MustParseCoins("")
	msg2 := NewMsgRun(addr, coins, files)
	_, err := env.vmk.Run(ctx, msg2)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "Sub: ephemeral realms cannot mint sub-identities")
}

// Call Run with stdlibs.
func TestVMKeeperRunImportStdlibs(t *testing.T) {
	env := setupTestEnv()
	testVMKeeperRunImportStdlibs(t, env)
}

// Call Run with stdlibs, "cold" loading the standard libraries
func TestVMKeeperRunImportStdlibsColdStdlibLoad(t *testing.T) {
	env := setupTestEnvCold()
	testVMKeeperRunImportStdlibs(t, env)
}

func testVMKeeperRunImportStdlibs(t *testing.T, env testEnv) {
	t.Helper()

	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)

	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "script.gno", Body: `
package main

import "chain/runtime/unsafe"

func main() {
	addr := unsafe.OriginCaller()
	println("hello world!", addr)
}
`},
	}

	coins := std.MustParseCoins("")
	msg2 := NewMsgRun(addr, coins, files)
	res, err := env.vmk.Run(ctx, msg2)
	assert.NoError(t, err)
	expectedString := fmt.Sprintf("hello world! %s\n", addr.String())
	assert.Equal(t, expectedString, res)
}

func TestVMKeeperRunImportDraft(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create test package.
	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{
			Name: "gnomod.toml",
			Body: `module = "gno.land/r/test"
gno = "0.9"
draft = true`,
		},
		{
			Name: "test.gno",
			Body: `package test

func Echo(cur realm) string {
	return "hello world"
}`,
		},
	}
	ctx = ctx.WithBlockHeader(&bft.Header{ChainID: "test-chain-id", Height: 0})
	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	ctx = ctx.WithBlockHeader(&bft.Header{ChainID: "test-chain-id", Height: 42})

	// Msg Run Echo function.
	coins := std.MustParseCoins("")
	files = []*std.MemFile{
		{
			Name: "main.gno",
			Body: `
package main

import "gno.land/r/test"

func main(cur realm) {
	msg := test.Echo(cross(cur))
	println(msg)
}
`,
		},
	}
	msg2 := NewMsgRun(addr, coins, files)
	res, err := env.vmk.Run(ctx, msg2)
	assert.NoError(t, err)
	assert.Equal(t, "hello world\n", res)

	commitAndAssertRunNodesDropped(t, env, ctx, msg2.Package.Path)
	assert.NotNil(t, env.vmk.gnoStore.GetBlockNodeSafe(gnolang.PackageNodeLocation(pkgPath)))

	ctx = env.vmk.MakeGnoTransactionStore(env.ctx)
	res, err = env.vmk.Run(ctx, NewMsgRun(addr, coins, files))
	assert.NoError(t, err)
	assert.Equal(t, "hello world\n", res)
}

func commitAndAssertRunNodesDropped(t *testing.T, env testEnv, ctx sdk.Context, runPath string) {
	t.Helper()
	pn := env.vmk.getGnoTransactionStore(ctx).GetBlockNodeSafe(gnolang.PackageNodeLocation(runPath))
	require.NotNil(t, pn)
	locs := []gnolang.Location{pn.GetLocation()}
	for _, fn := range pn.(*gnolang.PackageNode).FileSet.Files {
		locs = append(locs, fn.GetLocation())
	}
	env.vmk.CommitGnoTransactionStore(ctx)
	for _, loc := range locs {
		assert.True(t, env.vmk.gnoStore.GetBlockNodeSafe(loc) == nil, "ephemeral node published: %v", loc)
	}
}

func TestVMKeeperRunImportPrivate(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create test package 1.
	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{
			Name: "gnomod.toml",
			Body: `module = "gno.land/r/test"
gno = "0.9"
private = true`,
		},
		{
			Name: "test.gno",
			Body: `package test

func Echo(cur realm) string {
	return "hello world"
}`,
		},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	assert.Nil(t, env.vmk.getGnoTransactionStore(ctx).GetPackage(pkgPath, false))
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	files = []*std.MemFile{
		{
			Name: "main.gno",
			Body: `
package main

import "gno.land/r/test"

func main(cur realm) {
	msg := test.Echo(cross(cur))
	println(msg)
}
`,
		},
	}

	// Msg Run Echo function.
	coins := std.MustParseCoins("")
	msg2 := NewMsgRun(addr, coins, files)
	_, err = env.vmk.Run(ctx, msg2)
	assert.Error(t, err, ErrTypeCheck(gnolang.ImportPrivateError{PkgPath: pkgPath}))
}

func TestNumberOfArgsError(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create test package.
	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{
			Name: "test.gno",
			Body: `package test

func Echo(cur realm, msg string) string { // XXX remove crossing call ?
	return "echo:"+msg
}`,
		},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	// Call Echo function with wrong number of arguments
	coins := std.MustParseCoins(ugnot.ValueString(1))
	msg2 := NewMsgCall(addr, coins, pkgPath, "Echo", []string{"hello world", "extra arg"})
	assert.PanicsWithValue(
		t,
		"wrong number of arguments in call to Echo: want 2 got 3",
		func() {
			env.vmk.Call(ctx, msg2)
		},
	)
}

func TestNonCrossingCallError(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create test package.
	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{
			Name: "test.gno",
			Body: `package test
			
func Echo(msg string) string {
	return "echo:"+msg
}
	
func EmptyCall() {
	return
}

`,
		},
	}
	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg1)
	assert.NoError(t, err)

	// Call Echo function which is not a crossing call
	coins := std.MustParseCoins(ugnot.ValueString(1))
	msg2 := NewMsgCall(addr, coins, pkgPath, "Echo", []string{"hello world"})
	assert.PanicsWithValue(
		t,
		"function Echo is non-crossing and cannot be called with MsgCall; query with vm/qeval or use MsgRun",
		func() {
			env.vmk.Call(ctx, msg2)
		},
	)

	// Call EmptyCall function which is not a crossing call
	msg3 := NewMsgCall(addr, coins, pkgPath, "EmptyCall", []string{})
	assert.PanicsWithValue(
		t,
		"function EmptyCall is non-crossing and cannot be called with MsgCall; query with vm/qeval or use MsgRun",
		func() {
			env.vmk.Call(ctx, msg3)
		},
	)
}

func TestVMKeeperReinitialize(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)
	assert.True(t, env.bankk.GetCoins(ctx, addr).IsEqual(initialBalance))

	// Create test package.
	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "init.gno", Body: `
package test

func Echo(cur realm, msg string) string {
	return "echo:"+msg
}`},
	}

	msg1 := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg1)
	require.NoError(t, err)

	// Run Echo function.
	msg2 := NewMsgCall(addr, nil, pkgPath, "Echo", []string{"hello world"})
	res, err := env.vmk.Call(ctx, msg2)
	require.NoError(t, err)
	assert.Equal(t, `("echo:hello world" string)`+"\n\n", res)

	// Clear out gnovm and reinitialize.
	env.vmk.gnoStore = nil
	mcw := env.ctx.MultiStore().MultiCacheWrap()
	env.vmk.Initialize(log.NewNoopLogger(), mcw)
	mcw.MultiWrite()

	// Run echo again, and it should still work.
	res, err = env.vmk.Call(ctx, msg2)
	require.NoError(t, err)
	assert.Equal(t, `("echo:hello world" string)`+"\n\n", res)
}

// A restarting node re-preprocesses every stored package, so packages each
// admitted under maxAllocTx must still boot when together they are over it.
// Not parallel: it lowers maxAllocTx.
func TestVMKeeperReinitializeOverAllocCap(t *testing.T) {
	prev := maxAllocTx
	maxAllocTx = 2_000_000
	t.Cleanup(func() { maxAllocTx = prev })

	env := setupTestEnv()
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	env.acck.SetAccount(env.ctx, env.acck.NewAccountWithAddress(env.ctx, addr))
	env.bankk.SetCoins(env.ctx, addr, initialBalance)

	// Preprocess charges 384 bytes per new(i) call site, so each package
	// charges about 770 KB at boot: under the cap alone, over it together
	// even without the stdlibs.
	sites := strings.Repeat("new(i),", 2000)
	var paths []string
	for i := range 3 {
		pkgPath := fmt.Sprintf("gno.land/r/test/p%d", i)
		files := []*std.MemFile{
			{Name: "a.gno", Body: fmt.Sprintf("package p%d\n\ntype i int\n\nfunc F(cur realm) int { return len([]*i{%s}) }\n", i, sites)},
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		}
		txCtx := env.vmk.MakeGnoTransactionStore(env.ctx)
		require.NoError(t, env.vmk.AddPackage(txCtx, NewMsgAddPackage(addr, pkgPath, files)))
		env.vmk.CommitGnoTransactionStore(txCtx)
		paths = append(paths, pkgPath)
	}

	env.vmk.gnoStore = nil
	mcw := env.ctx.MultiStore().MultiCacheWrap()
	require.NotPanics(t, func() { env.vmk.Initialize(log.NewNoopLogger(), mcw) })
	mcw.MultiWrite()

	for _, pkgPath := range paths {
		txCtx := env.vmk.MakeGnoTransactionStore(env.ctx)
		res, err := env.vmk.Call(txCtx, NewMsgCall(addr, nil, pkgPath, "F", nil))
		require.NoError(t, err)
		assert.Equal(t, "(2000 int)\n\n", res)
	}
}

func Test_loadStdlibPackage(t *testing.T) {
	mdb := memdb.NewMemDB()
	cs := dbadapter.StoreConstructor(mdb, types.StoreOptions{})

	gs := gnolang.NewStore(nil, cs, cs)
	assert.PanicsWithError(t, `failed loading stdlib "notfound": does not exist`, func() {
		loadStdlibPackage("notfound", os.DirFS("testdata"), gs)
	})
	assert.PanicsWithError(t, `failed loading stdlib "emptystdlib": package has no files`, func() {
		loadStdlibPackage("emptystdlib", os.DirFS("testdata"), gs)
	})
}

func TestVMKeeperAddPackage_DevelopmentModeFails(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)

	const pkgPath = "gno.land/r/testdev"
	// gnomod.toml with develop = 1
	gnomodToml := `[module]
path = "gno.land/r/testdev"

[gno]
version = "0.9"

[develop]
[[develop.replace]]
old = "foo"
new = "bar"
`
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnomodToml},
		{Name: "test.gno", Body: `package testdev
func Echo(cur realm) string { return "dev" }`},
	}
	msg := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg)
	assert.Error(t, err, ErrInvalidPackage(""))
}

func TestVMKeeperAddPackage_PatchGnomodToml(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("addr2"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)

	const pkgPath = "gno.land/r/testpatch"
	gnomodToml := `module = "gno.land/r/anothername"
gno = "0.9"
`
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnomodToml},
		{Name: "test.gno", Body: `package testpatch
func Echo(cur realm) string { return "patched" }`},
	}
	msg := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg)
	require.NoError(t, err)

	// Check that gnomod.toml was patched
	store := env.vmk.getGnoTransactionStore(ctx)

	memFile := store.GetMemFile(pkgPath, "gnomod.toml")
	mpkg, err := gnomod.ParseBytes("gnomod.toml", []byte(memFile.Body))
	require.NoError(t, err)
	expected := `module = "gno.land/r/testpatch"
gno = "0.9"

[addpkg]
  creator = "g1cq2j7y4utseeatek2alfy5ttaphjrtdx67mg8v"
  height = 42
`
	// XXX: custom height
	assert.Equal(t, expected, mpkg.WriteString())
}

func TestProcessStorageDeposit(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Give "addr1" some gnots.
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)

	// Create a test package and it's dependence.
	pkgPathFoo := "gno.land/r/foo"
	files := []*std.MemFile{
		{Name: "foo.gno", Body: `
package foo

var Msg string
func Bar(cur realm, msg string){
	Msg = msg
}`},
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPathFoo)},
	}

	msg := NewMsgAddPackage(addr, pkgPathFoo, files)
	err := env.vmk.AddPackage(ctx, msg)
	assert.NoError(t, err)
	// varify the account balance
	depAddrFoo := gnolang.DeriveStorageDepositCryptoAddr(pkgPathFoo)
	userBalance := env.bankk.GetCoins(ctx, addr)
	depFoo := env.bankk.GetCoins(ctx, depAddrFoo)
	assert.True(t, userBalance.Add(depFoo).IsEqual(initialBalance))

	pkgPathTest := "gno.land/r/test"
	files = []*std.MemFile{
		{Name: "foo.gno", Body: `
package test
import "gno.land/r/foo"

var Msg string
func Echo(cur realm, msg string){
	Msg = msg
	foo.Bar(cross(cur), msg)
}`},
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPathTest)},
	}
	msg = NewMsgAddPackage(addr, pkgPathTest, files)
	err = env.vmk.AddPackage(ctx, msg)
	assert.NoError(t, err)
	// Varify the account balance
	depAddrTest := gnolang.DeriveStorageDepositCryptoAddr(pkgPathTest)
	userBalance = env.bankk.GetCoins(ctx, addr)
	depTest := env.bankk.GetCoins(ctx, depAddrTest)
	assert.True(t, userBalance.Add(depTest).Add(depFoo).IsEqual(initialBalance))

	// Run Echo function.
	msg2 := NewMsgCall(addr, std.Coins{}, pkgPathTest, "Echo", []string{"hello world"})
	msg2.MaxDeposit = std.MustParseCoins(ugnot.ValueString(9000))
	_, err = env.vmk.Call(ctx, msg2)
	assert.NoError(t, err)

	// Verify that the combined deposit equals msg2.MaxDeposit.
	depDeltaTest := env.bankk.GetCoins(ctx, depAddrTest).Sub(depTest)
	depDeltaFoo := env.bankk.GetCoins(ctx, depAddrFoo).Sub(depFoo)
	assert.True(t, depDeltaTest.Add(depDeltaFoo).IsEqual(msg2.MaxDeposit))
}

// TestVMKeeper_RealmDiffIterationDeterminism is a regression test for issue #4580.
// It verifies that the processStorageDeposit function iterates over realms
// in a deterministic order by sorting the realm paths before iteration.
// Without the fix, different runs would produce different error messages
// due to non-deterministic map iteration order.
func TestVMKeeper_RealmDiffIterationDeterminism(t *testing.T) {
	// This test creates multiple realms with different names that would iterate
	// in different orders in a map. It then triggers storage operations that
	// exceed the deposit limit, causing processStorageDeposit to fail.
	// The specific error message depends on which realm is processed first.
	// With proper sorting in processStorageDeposit, the error should be
	// deterministic across multiple runs.
	const numRuns = 5

	runOperations := func() (string, error) {
		env := setupTestEnv()
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

		caller := crypto.AddressFromPreimage([]byte("caller"))
		acc := env.acck.NewAccountWithAddress(ctx, caller)
		env.acck.SetAccount(ctx, acc)

		// Give enough coins for package creation
		env.bankk.SetCoins(ctx, caller, std.MustParseCoins(ugnot.ValueString(100_000_000)))

		// Create realms with names designed to have different map iteration orders
		realms := []string{
			"gno.land/r/test/realm_aaa",
			"gno.land/r/test/realm_zzz",
			"gno.land/r/test/realm_mmm",
			"gno.land/r/test/realm_001",
			"gno.land/r/test/realm_999",
			"gno.land/r/test/realm_abc",
			"gno.land/r/test/realm_xyz",
			"gno.land/r/test/realm_123",
			"gno.land/r/test/realm_789",
			"gno.land/r/test/realm_def",
		}

		// Create each realm
		for i, realmPath := range realms {
			files := []*std.MemFile{
				{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(realmPath)},
				{
					Name: "realm.gno",
					Body: fmt.Sprintf(`package %s

var storage []string

func UpdateStorage(cur realm, n int) {
	// Force storage growth based on realm index
	for i := 0; i < n+%d*100; i++ {
		storage = append(storage, "data_data_data_data")
	}
}`, path.Base(realmPath), i),
				},
			}
			msg := NewMsgAddPackage(caller, realmPath, files)
			err := env.vmk.AddPackage(ctx, msg)
			require.NoError(t, err)
		}

		// Create master realm
		masterPath := "gno.land/r/test/master"

		// Build imports and calls dynamically
		var imports strings.Builder
		var calls strings.Builder
		for _, realmPath := range realms {
			alias := path.Base(realmPath)
			imports.WriteString(fmt.Sprintf("\t%s \"%s\"\n", alias, realmPath))
			calls.WriteString(fmt.Sprintf("\t%s.UpdateStorage(cross(cur), 500)\n", alias))
		}

		masterCode := fmt.Sprintf(`package master

import (
%s)

func UpdateAll(cur realm) {
%s}`, imports.String(), calls.String())

		masterFiles := []*std.MemFile{
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(masterPath)},
			{Name: "master.gno", Body: masterCode},
		}
		msg := NewMsgAddPackage(caller, masterPath, masterFiles)
		err := env.vmk.AddPackage(ctx, msg)
		require.NoError(t, err)

		// Call with limited deposit to force errors in processStorageDeposit
		// The error will depend on which realms get processed first
		callMsg := NewMsgCall(caller, std.Coins{}, masterPath, "UpdateAll", []string{})
		callMsg.MaxDeposit = std.MustParseCoins(ugnot.ValueString(20_000_000))

		// Capture the error - it should vary based on iteration order
		_, err = env.vmk.Call(ctx, callMsg)

		env.vmk.CommitGnoTransactionStore(ctx)

		// Return error string which should vary with iteration order
		if err != nil {
			return err.Error(), err
		}
		return "no_error", nil
	}

	// Track first error message as baseline
	firstMsg, _ := runOperations()

	// Check subsequent runs for differences
	for i := 1; i < numRuns; i++ {
		errMsg, _ := runOperations()

		// If we find a different error message, it indicates non-deterministic behavior.
		// This should NOT happen with the sorting fix in processStorageDeposit.
		if errMsg != firstMsg {
			t.Fatalf("Non-deterministic behavior detected at run %d!\nFirst error: %s\nDifferent error at run %d: %s\n\nThis indicates the determinism fix in processStorageDeposit is not working correctly.",
				i+1, firstMsg, i+1, errMsg)
		}

		// Force GC and allocations to change runtime state
		runtime.GC()
		// Create some allocations to change heap state
		temp := make([]map[string]int, 100)
		for j := range temp {
			temp[j] = make(map[string]int)
			temp[j]["key"] = j
		}
	}

	// All runs produced identical results - this is expected with the fix applied
	t.Logf("SUCCESS: All %d runs produced identical results, confirming deterministic behavior", numRuns)
}

// TestStorageDepositPriceIncrease verifies that increasing StoragePrice via
// governance does NOT prevent realms from releasing storage. The proportional
// refund ensures users get back what they deposited regardless of price changes.
func TestStorageDepositPriceIncrease(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(10_000_000_000)))

	// Step 1: Deploy realm at default StoragePrice (100 ugnot/byte).
	const pkgPath = "gno.land/r/test/priceup"
	files := storageRealmFiles("priceup", pkgPath)

	msg := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg)
	require.NoError(t, err)

	depAddr := gnolang.DeriveStorageDepositCryptoAddr(pkgPath)

	// Record base storage from package deployment.
	info, err := env.vmk.QueryStorage(ctx, pkgPath)
	require.NoError(t, err)
	baseStorage, baseDeposit := parseStorageInfo(t, info)
	require.True(t, baseStorage > 0, "package deployment should use storage")
	require.Equal(t, baseStorage*100, baseDeposit, "deposit should equal storage * price(100)")

	// Step 2: Allocate 500KB of data.
	callMsg := NewMsgCall(addr, std.Coins{}, pkgPath, "Allocate", []string{"500000"})
	callMsg.MaxDeposit = std.MustParseCoins(ugnot.ValueString(5_000_000_000))
	_, err = env.vmk.Call(ctx, callMsg)
	require.NoError(t, err)

	info, err = env.vmk.QueryStorage(ctx, pkgPath)
	require.NoError(t, err)
	storageAfterAlloc, depositAfterAlloc := parseStorageInfo(t, info)
	require.True(t, storageAfterAlloc > baseStorage+400000, "storage should grow by ~500KB")

	// Step 3: Increase StoragePrice to 1000 ugnot/byte (10x increase).
	params := env.vmk.GetParams(ctx)
	params.StoragePrice = "1000ugnot"
	err = env.vmk.SetParams(ctx, params)
	require.NoError(t, err)

	// Verify price change doesn't affect stored realm state.
	info, err = env.vmk.QueryStorage(ctx, pkgPath)
	require.NoError(t, err)
	storageUnchanged, depositUnchanged := parseStorageInfo(t, info)
	require.Equal(t, storageAfterAlloc, storageUnchanged, "price change should not affect storage")
	require.Equal(t, depositAfterAlloc, depositUnchanged, "price change should not affect deposit")

	// Step 4: Free data after price increase
	userBalanceBefore := env.bankk.GetCoins(ctx, addr)
	freeMsg := NewMsgCall(addr, std.Coins{}, pkgPath, "Free", []string{})
	freeMsg.MaxDeposit = std.MustParseCoins(ugnot.ValueString(1_000_000))
	_, err = env.vmk.Call(ctx, freeMsg)
	require.NoError(t, err, "Free should succeed after price increase with proportional refund")

	info, err = env.vmk.QueryStorage(ctx, pkgPath)
	require.NoError(t, err)
	storageFinal, depositFinal := parseStorageInfo(t, info)
	userBalanceAfter := env.bankk.GetCoins(ctx, addr)
	refund := userBalanceAfter.AmountOf(ugnot.Denom) - userBalanceBefore.AmountOf(ugnot.Denom)

	require.True(t, storageFinal < storageAfterAlloc, "storage should decrease after free")
	require.True(t, depositFinal < depositAfterAlloc, "deposit should decrease after free")
	require.True(t, refund > 0, "user should receive proportional refund")

	// Core of the fix: freed bytes are refunded at the price they were LOCKED
	// at (100), not the current price (1000). Pricing the unlock at the current
	// price would refund 10x, drain the deposit, and panic — the original bug.
	// Since every lock happened at price 100, deposit == storage*100 throughout
	// and the proportional refund is exactly released*100 with no rounding.
	released := int64(storageAfterAlloc - storageFinal)
	require.Equal(t, released*100, refund,
		"refund must price freed bytes at the lock-time price, not the current price")

	// Conservation: the realm's deposit drops by exactly the refund, and the
	// per-realm deposit address holds exactly the realm's remaining deposit.
	require.Equal(t, int64(depositAfterAlloc)-refund, int64(depositFinal),
		"deposit must decrease by exactly the refund")
	depositAddr := env.bankk.GetCoins(ctx, depAddr)
	require.Equal(t, int64(depositFinal), depositAddr.AmountOf(ugnot.Denom),
		"deposit address must hold exactly the realm's remaining deposit")

	// The proportional refund preserves the deposit/storage ratio, so the
	// retained storage is still valued at the original lock price.
	require.Equal(t, int64(storageFinal)*100, int64(depositFinal),
		"residual deposit must value retained storage at the lock price")
}

// TestStorageDepositPriceDecrease verifies that decreasing StoragePrice via
// governance does NOT cause permanent fund loss. The proportional refund
// ensures users get back what they deposited regardless of price changes.
func TestStorageDepositPriceDecrease(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(10_000_000_000)))

	// Step 1: Set high price and deploy realm at StoragePrice=1000.
	params := env.vmk.GetParams(ctx)
	params.StoragePrice = "1000ugnot"
	err := env.vmk.SetParams(ctx, params)
	require.NoError(t, err)

	const pkgPath = "gno.land/r/test/pricedown"
	files := storageRealmFiles("pricedown", pkgPath)

	msg := NewMsgAddPackage(addr, pkgPath, files)
	err = env.vmk.AddPackage(ctx, msg)
	require.NoError(t, err)

	depAddr := gnolang.DeriveStorageDepositCryptoAddr(pkgPath)

	info, err := env.vmk.QueryStorage(ctx, pkgPath)
	require.NoError(t, err)
	baseStorage, baseDeposit := parseStorageInfo(t, info)
	require.Equal(t, baseStorage*1000, baseDeposit, "deposit should equal storage * price(1000)")

	// Step 2: Allocate 500KB of data.
	callMsg := NewMsgCall(addr, std.Coins{}, pkgPath, "Allocate", []string{"500000"})
	callMsg.MaxDeposit = std.MustParseCoins(ugnot.ValueString(5_000_000_000))
	_, err = env.vmk.Call(ctx, callMsg)
	require.NoError(t, err)

	info, err = env.vmk.QueryStorage(ctx, pkgPath)
	require.NoError(t, err)
	storageAfterAlloc, depositAfterAlloc := parseStorageInfo(t, info)

	// Step 3: Decrease StoragePrice to 100 ugnot/byte (10x decrease).
	params.StoragePrice = "100ugnot"
	err = env.vmk.SetParams(ctx, params)
	require.NoError(t, err)

	// Step 4: Free data after price decrease.
	userBalanceBefore := env.bankk.GetCoins(ctx, addr)
	freeMsg := NewMsgCall(addr, std.Coins{}, pkgPath, "Free", []string{})
	freeMsg.MaxDeposit = std.MustParseCoins(ugnot.ValueString(1_000_000))
	_, err = env.vmk.Call(ctx, freeMsg)
	require.NoError(t, err, "Free should succeed after price decrease")

	info, err = env.vmk.QueryStorage(ctx, pkgPath)
	require.NoError(t, err)
	storageFinal, depositFinal := parseStorageInfo(t, info)
	userBalanceAfter := env.bankk.GetCoins(ctx, addr)
	refund := userBalanceAfter.AmountOf(ugnot.Denom) - userBalanceBefore.AmountOf(ugnot.Denom)
	require.True(t, refund > 0, "user should receive proportional refund")

	// The fix: freed bytes are refunded at the price they were LOCKED at (1000),
	// not the current price (100). Pricing the unlock at the current price would
	// orphan 90% of the deposit in the deposit address forever — the original bug.
	// Since every lock happened at price 1000, deposit == storage*1000 throughout
	// and the proportional refund is exactly released*1000 with no rounding.
	released := int64(storageAfterAlloc - storageFinal)
	require.Equal(t, released*1000, refund,
		"refund must price freed bytes at the lock-time price, not the current price")

	// Conservation: the realm's deposit drops by exactly the refund, and the
	// per-realm deposit address holds exactly the realm's remaining deposit
	// (no funds orphaned).
	require.Equal(t, int64(depositAfterAlloc)-refund, int64(depositFinal),
		"deposit must decrease by exactly the refund")
	depositAddr := env.bankk.GetCoins(ctx, depAddr)
	require.Equal(t, int64(depositFinal), depositAddr.AmountOf(ugnot.Denom),
		"deposit address must hold exactly the realm's remaining deposit")

	// The proportional refund preserves the deposit/storage ratio, so the
	// retained storage is still valued at the original lock price.
	require.Equal(t, int64(storageFinal)*1000, int64(depositFinal),
		"residual deposit must value retained storage at the lock price")
}

// parseStorageInfo parses the "storage: X, deposit: Y" string from QueryStorage
// into storage and deposit values.
func parseStorageInfo(t *testing.T, info string) (storage uint64, deposit uint64) {
	t.Helper()
	_, err := fmt.Sscanf(info, "storage: %d, deposit: %d", &storage, &deposit)
	require.NoError(t, err, "failed to parse storage info: %s", info)
	return
}

// storageRealmFiles returns the .gno files for a test realm that can allocate
// and free a byte slice. Used by storage deposit price change tests.
func storageRealmFiles(pkgName, pkgPath string) []*std.MemFile {
	return []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{
			Name: "store.gno",
			Body: fmt.Sprintf(`package %s

var data []byte

func Allocate(cur realm, size int) {
	data = make([]byte, size)
}

func Free(cur realm) {
	data = nil
}`, pkgName),
		},
	}
}

// TestVMKeeperCLASignature tests CLA enforcement during package deployment.
// Uses a minimal inline CLA realm to test the keeper's CLA check mechanism
// without requiring the full govdao dependency chain.
func TestVMKeeperCLASignature(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Create admin and user addresses
	admin := crypto.AddressFromPreimage([]byte("admin"))
	user := crypto.AddressFromPreimage([]byte("user"))

	// Set up accounts with initial balance
	adminAcc := env.acck.NewAccountWithAddress(ctx, admin)
	env.acck.SetAccount(ctx, adminAcc)
	env.bankk.SetCoins(ctx, admin, initialBalance)

	userAcc := env.acck.NewAccountWithAddress(ctx, user)
	env.acck.SetAccount(ctx, userAcc)
	env.bankk.SetCoins(ctx, user, initialBalance)

	// Deploy a minimal inline CLA realm for testing.
	// This avoids deploying the full govdao dependency chain; the keeper test
	// only needs HasValidSignature, Sign, and a way to set the required hash.
	const claPkgPath = "gno.land/r/sys/cla"
	claFiles := []*std.MemFile{
		{Name: "cla.gno", Body: `package cla

import "chain/runtime/unsafe"

var (
	requiredHash string
	signatures   map[address]bool
)

func init() { signatures = make(map[address]bool) }

func SetRequiredHash(cur realm, newHash string) {
	requiredHash = newHash
	signatures = make(map[address]bool)
}

func Sign(cur realm, hash string) {
	if hash != requiredHash {
		panic("hash does not match required CLA hash")
	}
	caller := unsafe.PreviousRealm().Address()
	signatures[caller] = true
}

func HasValidSignature(addr address) bool {
	if requiredHash == "" {
		return true
	}
	return signatures[addr]
}
`},
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(claPkgPath)},
	}
	claMsg := NewMsgAddPackage(admin, claPkgPath, claFiles)
	err := env.vmk.AddPackage(ctx, claMsg)
	require.NoError(t, err, "failed to deploy inline cla realm")

	// Test 1: CLA disabled (empty hash) - user can deploy
	const userPkgPath1 = "gno.land/r/user/pkg1"
	userFiles1 := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(userPkgPath1)},
		{Name: "pkg.gno", Body: `package pkg1
func Hello(cur realm) string { return "hello" }`},
	}
	userMsg1 := NewMsgAddPackage(user, userPkgPath1, userFiles1)
	err = env.vmk.AddPackage(ctx, userMsg1)
	assert.NoError(t, err, "should allow deployment when CLA is disabled")

	// Test 2: Enable CLA - user should be blocked
	setHashMsg := NewMsgCall(admin, nil, claPkgPath, "SetRequiredHash", []string{"testhash123"})
	_, err = env.vmk.Call(ctx, setHashMsg)
	require.NoError(t, err)

	const userPkgPath2 = "gno.land/r/user/pkg2"
	userFiles2 := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(userPkgPath2)},
		{Name: "pkg.gno", Body: `package pkg2
func Hello(cur realm) string { return "hello" }`},
	}
	userMsg2 := NewMsgAddPackage(user, userPkgPath2, userFiles2)
	err = env.vmk.AddPackage(ctx, userMsg2)
	require.Error(t, err, "should block deployment when user hasn't signed CLA")
	assert.True(t, errors.Is(err, UnauthorizedUserError{}), "error should be UnauthorizedUserError, got: %v", err)

	// Test 3: User signs CLA - can deploy
	signMsg := NewMsgCall(user, nil, claPkgPath, "Sign", []string{"testhash123"})
	_, err = env.vmk.Call(ctx, signMsg)
	require.NoError(t, err)

	const userPkgPath3 = "gno.land/r/user/pkg3"
	userFiles3 := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(userPkgPath3)},
		{Name: "pkg.gno", Body: `package pkg3
func Hello(cur realm) string { return "hello" }`},
	}
	userMsg3 := NewMsgAddPackage(user, userPkgPath3, userFiles3)
	err = env.vmk.AddPackage(ctx, userMsg3)
	assert.NoError(t, err, "should allow deployment after signing CLA")

	// Test 4: Admin changes hash - user signature reset, blocked again
	setHashMsg2 := NewMsgCall(admin, nil, claPkgPath, "SetRequiredHash", []string{"newhash456"})
	_, err = env.vmk.Call(ctx, setHashMsg2)
	require.NoError(t, err)

	const userPkgPath4 = "gno.land/r/user/pkg4"
	userFiles4 := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(userPkgPath4)},
		{Name: "pkg.gno", Body: `package pkg4
func Hello(cur realm) string { return "hello" }`},
	}
	userMsg4 := NewMsgAddPackage(user, userPkgPath4, userFiles4)
	err = env.vmk.AddPackage(ctx, userMsg4)
	assert.Error(t, err, "should block after hash change resets signatures")

	// Test 5: Disable CLA - user can deploy again
	setHashMsg3 := NewMsgCall(admin, nil, claPkgPath, "SetRequiredHash", []string{""})
	_, err = env.vmk.Call(ctx, setHashMsg3)
	require.NoError(t, err)

	const userPkgPath5 = "gno.land/r/user/pkg5"
	userFiles5 := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(userPkgPath5)},
		{Name: "pkg.gno", Body: `package pkg5
func Hello(cur realm) string { return "hello" }`},
	}
	userMsg5 := NewMsgAddPackage(user, userPkgPath5, userFiles5)
	err = env.vmk.AddPackage(ctx, userMsg5)
	assert.NoError(t, err, "should allow deployment when CLA is disabled again")
}

// TestVMKeeperCLASignature_RealmNotDeployed tests that CLA check is skipped
// when the CLA realm is not yet deployed (bootstrap scenario).
func TestVMKeeperCLASignature_RealmNotDeployed(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Create user account
	user := crypto.AddressFromPreimage([]byte("user"))
	userAcc := env.acck.NewAccountWithAddress(ctx, user)
	env.acck.SetAccount(ctx, userAcc)
	env.bankk.SetCoins(ctx, user, initialBalance)

	// CLA realm is not deployed, but SysCLAPkgPath is set (default).
	// This must succeed to allow bootstrap (deploying the CLA realm itself).

	const userPkgPath = "gno.land/r/user/pkg1"
	userFiles := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(userPkgPath)},
		{Name: "pkg.gno", Body: `package pkg1
func Hello(cur realm) string { return "hello" }`},
	}
	userMsg := NewMsgAddPackage(user, userPkgPath, userFiles)
	err := env.vmk.AddPackage(ctx, userMsg)
	assert.NoError(t, err, "should allow deployment when CLA realm is not deployed (bootstrap)")
}

// TestSessionMsgCallSendCountsAgainstSpendLimit verifies that when a
// session-signed MsgCall carries a non-zero msg.Send, the VMKeeper's
// vm.bank.SendCoins transfer (caller → pkgAddr) routes through the
// bank.Keeper.SendCoins session hook and debits SpendLimit. This is
// the end-to-end pipeline: VMKeeper.Call -> vm.bank.SendCoins ->
// session hook.
//
// Note on the "in-realm draining" threat model: gno banker types
// restrict realms from draining master's arbitrary coins. Realms can
// only redirect the msg.Send amount (BankerTypeOriginSend) or spend
// their own pkg balance (BankerTypeRealmSend). So the material
// protection is on msg.Send itself, which this test exercises.
func TestSessionMsgCallSendCountsAgainstSpendLimit(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	// Fund master.
	master := crypto.AddressFromPreimage([]byte("master-mcsend"))
	masterAcc := env.acck.NewAccountWithAddress(ctx, master)
	env.acck.SetAccount(ctx, masterAcc)
	env.bankk.SetCoins(ctx, master, initialBalance)

	// Deploy a simple realm that accepts coins and keeps them. It must
	// read the envelope: this test's whole point is that a MsgCall send
	// counts against the session spend limit, and MsgCall rejects an
	// envelope no executing code observes.
	const pkgPath = "gno.land/r/absorb"
	files := []*std.MemFile{
		{Name: "absorb.gno", Body: `
package absorb

import "chain/runtime/unsafe"

func Absorb(cur realm) { _ = unsafe.OriginSend() }`},
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
	}
	require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(master, pkgPath, files)))

	// Create a session with 500k ugnot SpendLimit.
	_, sessionPub, sessionPubAddr := tu.KeyTestPubAddr()
	sa := env.acck.NewSessionAccount(ctx, master, sessionPub)
	da := sa.(std.DelegatedAccount)
	da.SetExpiresAt(0)
	da.SetSpendLimit(std.Coins{std.NewCoin("ugnot", 500_000)})
	da.SetSpendReset(ctx.BlockTime().Unix())
	env.acck.SetSessionAccount(ctx, master, sa)

	sessions := map[crypto.Address]std.DelegatedAccount{master: da}
	sessionCtx := ctx.WithValue(std.SessionAccountsContextKey{}, sessions)

	pkgAddr := gnolang.DerivePkgCryptoAddr(pkgPath)
	masterBefore := env.bankk.GetCoins(sessionCtx, master).AmountOf("ugnot")
	pkgBefore := env.bankk.GetCoins(sessionCtx, pkgAddr).AmountOf("ugnot")

	// Call 1: msg.Send = 200k → VMKeeper moves coins via vm.bank.SendCoins
	// → session hook fires → SpendUsed += 200k.
	msg1 := NewMsgCall(master, std.Coins{std.NewCoin("ugnot", 200_000)}, pkgPath, "Absorb", nil)
	_, err := env.vmk.Call(sessionCtx, msg1)
	require.NoError(t, err, "MsgCall with msg.Send within SpendLimit should succeed")

	// SpendUsed reflects the send.
	reloadedSA := env.acck.GetSessionAccount(sessionCtx, master, sessionPubAddr)
	require.NotNil(t, reloadedSA)
	assert.Equal(t, int64(200_000), reloadedSA.(std.DelegatedAccount).GetSpendUsed().AmountOf("ugnot"),
		"msg.Send must debit session SpendUsed via bank-keeper hook")

	// Coins moved master → pkg.
	masterAfter := env.bankk.GetCoins(sessionCtx, master).AmountOf("ugnot")
	pkgAfter := env.bankk.GetCoins(sessionCtx, pkgAddr).AmountOf("ugnot")
	assert.Equal(t, int64(200_000), masterBefore-masterAfter)
	assert.Equal(t, int64(200_000), pkgAfter-pkgBefore)

	// Call 2: msg.Send = 400k — remaining budget is 300k, must reject.
	msg2 := NewMsgCall(master, std.Coins{std.NewCoin("ugnot", 400_000)}, pkgPath, "Absorb", nil)
	_, err = env.vmk.Call(sessionCtx, msg2)
	require.Error(t, err, "msg.Send exceeding remaining SpendLimit must be rejected")

	// SpendUsed unchanged by the rejected call.
	reloadedSA = env.acck.GetSessionAccount(sessionCtx, master, sessionPubAddr)
	assert.Equal(t, int64(200_000), reloadedSA.(std.DelegatedAccount).GetSpendUsed().AmountOf("ugnot"))
}

// TestSessionStorageDepositExceedsLimit verifies that storage deposits
// triggered by session-signed MsgCall count against SpendLimit. A
// tight-budget session cannot grow realm state more than its remaining
// budget allows.
func TestSessionStorageDepositExceedsLimit(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	master := crypto.AddressFromPreimage([]byte("master-storage"))
	masterAcc := env.acck.NewAccountWithAddress(ctx, master)
	env.acck.SetAccount(ctx, masterAcc)
	env.bankk.SetCoins(ctx, master, initialBalance)

	// Deploy a realm that grows state when Grow is called.
	const pkgPath = "gno.land/r/growstate"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "growstate.gno", Body: `
package growstate

var Msg string

func Grow(cur realm, s string) {
	Msg = s
}`},
	}
	require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(master, pkgPath, files)))

	// Session with a SpendLimit so tight that any meaningful storage
	// growth will exceed it: 1 ugnot.
	_, sessionPub, sessionPubAddr := tu.KeyTestPubAddr()
	sa := env.acck.NewSessionAccount(ctx, master, sessionPub)
	da := sa.(std.DelegatedAccount)
	da.SetExpiresAt(0)
	da.SetSpendLimit(std.Coins{std.NewCoin("ugnot", 1)})
	da.SetSpendReset(ctx.BlockTime().Unix())
	env.acck.SetSessionAccount(ctx, master, sa)

	sessions := map[crypto.Address]std.DelegatedAccount{master: da}
	sessionCtx := ctx.WithValue(std.SessionAccountsContextKey{}, sessions)

	// Call Grow with a non-trivial string → requires storage deposit
	// many orders of magnitude above 1 ugnot.
	longStr := strings.Repeat("x", 256)
	msg := NewMsgCall(master, std.Coins{}, pkgPath, "Grow", []string{longStr})
	// Comfortably above the ~29_400ugnot the growth costs. A ceiling below
	// that refuses the call for want of deposit before the session is ever
	// consulted, which would leave the spend limit untested.
	msg.MaxDeposit = std.MustParseCoins(ugnot.ValueString(10_000_000))
	_, err := env.vmk.Call(sessionCtx, msg)
	require.Error(t, err, "storage deposit exceeding session SpendLimit must be rejected")
	require.Contains(t, err.Error(), "session",
		"the refusal must come from the spend limit, not the deposit ceiling")

	// Session's SpendUsed unchanged — the check rejected before persisting.
	reloadedSA := env.acck.GetSessionAccount(sessionCtx, master, sessionPubAddr)
	assert.Equal(t, int64(0), reloadedSA.(std.DelegatedAccount).GetSpendUsed().AmountOf("ugnot"))
}

// TestStorageDepositRespectsVesting pins the vesting check on the storage
// deposit, whose refund goes to whoever frees the storage, and its waiver
// under genesis replay.
func TestStorageDepositRespectsVesting(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	deployer := crypto.AddressFromPreimage([]byte("vesting-deployer"))
	env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, deployer))
	env.bankk.SetCoins(ctx, deployer, initialBalance)

	const pkgPath = "gno.land/r/vestgrow"
	require.NoError(t, env.vmk.AddPackage(ctx,
		NewMsgAddPackage(deployer, pkgPath, storageRealmFiles("vestgrow", pkgPath))))

	// Every coin the vester holds stays locked until the cliff.
	const cliff = int64(2_000_000_000)
	vester := crypto.AddressFromPreimage([]byte("vesting-caller"))
	acc := env.acck.NewAccountWithAddress(ctx, vester)
	acc.SetVesting(std.VestingSchedule{
		OriginalVesting: initialBalance,
		EndTime:         cliff,
		Type:            std.VestingDelayed,
	})
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, vester, initialBalance)

	escrow := gnolang.DeriveStorageDepositCryptoAddr(pkgPath)
	escrowBefore := env.bankk.GetCoins(ctx, escrow).AmountOf(ugnot.Denom)

	allocate := func(ctx sdk.Context, size string) error {
		msg := NewMsgCall(vester, std.Coins{}, pkgPath, "Allocate", []string{size})
		msg.MaxDeposit = std.MustParseCoins(ugnot.ValueString(10_000_000))
		_, err := env.vmk.Call(ctx, msg)
		return err
	}

	err := allocate(ctx, "256")
	require.Error(t, err, "a deposit must not be paid from locked coins")
	require.Contains(t, err.Error(), "vesting locked coins")
	assert.Equal(t, initialBalance, env.bankk.GetCoins(ctx, vester))
	assert.Equal(t, escrowBefore, env.bankk.GetCoins(ctx, escrow).AmountOf(ugnot.Denom))

	// Genesis replay keeps the outcome the replayed chain gave the deposit.
	// Each call grows the bytes, since a refused one still leaves its bytes in
	// this test store.
	replay := ctx.WithValue(auth.GenesisReplayKey{}, true)
	require.NoError(t, allocate(replay, "512"), "a replayed deposit must not be refused")
	escrowReplayed := env.bankk.GetCoins(ctx, escrow).AmountOf(ugnot.Denom)
	assert.Greater(t, escrowReplayed, escrowBefore)

	// Once the cliff passes, the same coins pay the deposit.
	vested := ctx.WithBlockHeader(&bft.Header{
		ChainID: ctx.ChainID(), Height: ctx.BlockHeight(), Time: time.Unix(cliff, 0),
	})
	require.NoError(t, allocate(vested, "1024"))
	assert.Greater(t, env.bankk.GetCoins(vested, escrow).AmountOf(ugnot.Denom), escrowReplayed)
}

// TestStorageDepositSkipsRestrictionAndChargesSessionOnce pins the two checks
// the deposit charge skips: a restricted denom must not refuse it, and the
// session limit is charged once, by lockStorageDeposit itself.
func TestStorageDepositSkipsRestrictionAndChargesSessionOnce(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	master := crypto.AddressFromPreimage([]byte("restricted-master"))
	env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, master))
	env.bankk.SetCoins(ctx, master, initialBalance)

	const pkgPath = "gno.land/r/restrictgrow"
	require.NoError(t, env.vmk.AddPackage(ctx,
		NewMsgAddPackage(master, pkgPath, storageRealmFiles("restrictgrow", pkgPath))))

	// ugnot restricted, master not on the token-lock whitelist.
	env.bankk.SetRestrictedDenoms(ctx, []string{ugnot.Denom})

	_, sessionPub, sessionPubAddr := tu.KeyTestPubAddr()
	sa := env.acck.NewSessionAccount(ctx, master, sessionPub)
	da := sa.(std.DelegatedAccount)
	da.SetExpiresAt(0)
	da.SetSpendLimit(std.Coins{std.NewCoin(ugnot.Denom, 10_000_000)})
	da.SetSpendReset(ctx.BlockTime().Unix())
	env.acck.SetSessionAccount(ctx, master, sa)
	sessionCtx := ctx.WithValue(std.SessionAccountsContextKey{},
		map[crypto.Address]std.DelegatedAccount{master: da})

	escrow := gnolang.DeriveStorageDepositCryptoAddr(pkgPath)
	escrowBefore := env.bankk.GetCoins(ctx, escrow).AmountOf(ugnot.Denom)

	msg := NewMsgCall(master, std.Coins{}, pkgPath, "Allocate", []string{"256"})
	msg.MaxDeposit = std.MustParseCoins(ugnot.ValueString(10_000_000))
	_, err := env.vmk.Call(sessionCtx, msg)
	require.NoError(t, err, "a restricted denom must not refuse the storage deposit")

	paid := env.bankk.GetCoins(ctx, escrow).AmountOf(ugnot.Denom) - escrowBefore
	require.Positive(t, paid)
	reloaded := env.acck.GetSessionAccount(sessionCtx, master, sessionPubAddr).(std.DelegatedAccount)
	used := reloaded.GetSpendUsed().AmountOf(ugnot.Denom)
	assert.Equal(t, paid, used, "the session limit must be charged the deposit once")
}

func TestVMKeeperEvalJSONFormatting2(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(9000000)))

	tests := []struct {
		name      string
		pkgBody   string
		expr      string
		checkStrs []string // substrings that must appear in output
	}{
		{
			name:    "JSON string",
			pkgBody: `func GetString() string { return "hello" }`,
			expr:    "GetString()",
			checkStrs: []string{
				`/gno.PrimitiveType`,
				`/gno.StringValue`,
				`"value":"hello"`,
			},
		},
		{
			name:    "JSON integer",
			pkgBody: `func GetInt() int { return 42 }`,
			expr:    "GetInt()",
			checkStrs: []string{
				`/gno.PrimitiveType`,
				`"N":`, // int value in base64
			},
		},
		{
			name:    "JSON boolean",
			pkgBody: `func GetBool() bool { return true }`,
			expr:    "GetBool()",
			checkStrs: []string{
				`/gno.PrimitiveType`,
				`"N":`, // bool value in base64
			},
		},
		{
			name:    "JSON bytes",
			pkgBody: `func GetBytes() []byte { return []byte("test") }`,
			expr:    "GetBytes()",
			checkStrs: []string{
				`/gno.SliceType`,
				`/gno.SliceValue`,
				`/gno.ArrayValue`,
				`"Data":"dGVzdA=="`,
				`"Length":"4"`,
			},
		},
		{
			name:    "JSON multiple values",
			pkgBody: `func GetMulti() (string, int) { return "hello", 42 }`,
			expr:    "GetMulti()",
			checkStrs: []string{
				`/gno.PrimitiveType`,
				`"value":"hello"`,
				`"N":`, // int value
			},
		},
	}

	for i, tc := range tests {
		pkgPath := fmt.Sprintf("gno.land/r/hello%d", i)
		pkgName := fmt.Sprintf("hello%d", i)
		pkgBody := fmt.Sprintf("package %s\n%s", pkgName, tc.pkgBody)
		t.Run(tc.name, func(t *testing.T) {
			files := []*std.MemFile{
				{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
				{Name: "hello.gno", Body: pkgBody},
			}

			msg1 := NewMsgAddPackage(addr, pkgPath, files)
			err := env.vmk.AddPackage(ctx, msg1)
			assert.NoError(t, err)
			env.vmk.CommitGnoTransactionStore(ctx)

			res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, tc.expr)
			require.NoError(t, err)
			// Verify valid JSON
			var result map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(res), &result))
			require.Contains(t, string(result["results"]), "@type")
			for _, s := range tc.checkStrs {
				assert.Contains(t, res, s)
			}
		})
	}
}

// TestVMKeeperEvalJSONPersistedObjects tests JSON output for persisted realm objects
// with real ObjectIDs stored in the database.
func TestVMKeeperEvalJSONPersistedObjects(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(20000000)))

	t.Run("persisted_struct_pointer_with_objectid", func(t *testing.T) {
		pkgPath := "gno.land/r/test/persisted1"
		pkgBody := `package persisted1

type Item struct {
	ID   int
	Name string
}

var item *Item

func init() {
	item = &Item{ID: 42, Name: "test item"}
}

func GetItem() *Item {
	return item
}`

		files := []*std.MemFile{
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
			{Name: "item.gno", Body: pkgBody},
		}

		msg := NewMsgAddPackage(addr, pkgPath, files)
		err := env.vmk.AddPackage(ctx, msg)
		require.NoError(t, err)
		env.vmk.CommitGnoTransactionStore(ctx)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetItem()")
		require.NoError(t, err)

		// Verify Amino format: PointerType wrapping RefType
		assert.Contains(t, res, `/gno.PointerType`)
		assert.Contains(t, res, `"ID":"gno.land/r/test/persisted1.Item"`)
		// Pointer shows RefValue to the persisted object
		assert.Contains(t, res, `/gno.PointerValue`)
		assert.Contains(t, res, `/gno.RefValue`)
		// RefValue contains queryable ObjectID
		assert.Contains(t, res, `"ObjectID":"`)
	})

	t.Run("persisted_map", func(t *testing.T) {
		pkgPath := "gno.land/r/test/persisted4"
		pkgBody := `package persisted4

var data map[string]int

func init() {
	data = make(map[string]int)
	data["one"] = 1
	data["two"] = 2
}

func GetData() map[string]int {
	return data
}`

		files := []*std.MemFile{
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
			{Name: "map.gno", Body: pkgBody},
		}

		msg := NewMsgAddPackage(addr, pkgPath, files)
		err := env.vmk.AddPackage(ctx, msg)
		require.NoError(t, err)
		env.vmk.CommitGnoTransactionStore(ctx)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetData()")
		require.NoError(t, err)

		// Verify Amino format - persisted map shows as MapType + RefValue
		assert.Contains(t, res, `/gno.MapType`)
		assert.Contains(t, res, `/gno.RefValue`)
		assert.Contains(t, res, `"ObjectID":"`)
	})

	t.Run("persisted_declared_type", func(t *testing.T) {
		pkgPath := "gno.land/r/test/persisted7"
		pkgBody := `package persisted7

type Amount int64

var amount Amount

func init() {
	amount = 1000
}

func GetAmount() Amount {
	return amount
}`

		files := []*std.MemFile{
			{Name: "a.gno", Body: pkgBody},
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		}

		msg := NewMsgAddPackage(addr, pkgPath, files)
		err := env.vmk.AddPackage(ctx, msg)
		require.NoError(t, err)
		env.vmk.CommitGnoTransactionStore(ctx)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetAmount()")
		require.NoError(t, err)

		// Verify Amino format for declared type: RefType with ID
		assert.Contains(t, res, `"ID":"gno.land/r/test/persisted7.Amount"`)
		assert.Contains(t, res, `/gno.RefType`)
		// Primitive value stored in N (base64)
		assert.Contains(t, res, `"N":`)
	})

	t.Run("persisted_error_type", func(t *testing.T) {
		pkgPath := "gno.land/r/test/persisted8"
		pkgBody := `package persisted8

type CustomError struct {
	Code    int
	Message string
}

func (e *CustomError) Error() string {
	return e.Message
}

var lastError *CustomError

func init() {
	lastError = &CustomError{Code: 404, Message: "not found"}
}

func GetError() error {
	return lastError
}`

		files := []*std.MemFile{
			{Name: "a.gno", Body: pkgBody},
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		}

		msg := NewMsgAddPackage(addr, pkgPath, files)
		err := env.vmk.AddPackage(ctx, msg)
		require.NoError(t, err)
		env.vmk.CommitGnoTransactionStore(ctx)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetError()")
		require.NoError(t, err)

		// Verify Amino format: PointerType wrapping RefType
		assert.Contains(t, res, `/gno.PointerType`)
		assert.Contains(t, res, `"ID":"gno.land/r/test/persisted8.CustomError"`)
		// Shows as PointerValue with RefValue to the persisted struct
		assert.Contains(t, res, `/gno.PointerValue`)
		assert.Contains(t, res, `/gno.RefValue`)
		// @error is populated from the result's .Error() method.
		assert.Contains(t, res, `"@error":"not found"`)
	})

	t.Run("persisted_json_tags", func(t *testing.T) {
		pkgPath := "gno.land/r/test/persisted9"
		pkgBody := `package persisted9

type Person struct {
	FirstName string ` + "`json:\"first_name\"`" + `
	LastName  string ` + "`json:\"last_name\"`" + `
	Age       int    ` + "`json:\"age,omitempty\"`" + `
}

var person *Person

func init() {
	person = &Person{FirstName: "John", LastName: "Doe", Age: 30}
}

func GetPerson() *Person {
	return person
}`

		files := []*std.MemFile{
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
			{Name: "person.gno", Body: pkgBody},
		}

		msg := NewMsgAddPackage(addr, pkgPath, files)
		err := env.vmk.AddPackage(ctx, msg)
		require.NoError(t, err)
		env.vmk.CommitGnoTransactionStore(ctx)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetPerson()")
		require.NoError(t, err)

		// Verify Amino format: PointerType wrapping RefType
		assert.Contains(t, res, `/gno.PointerType`)
		assert.Contains(t, res, `"ID":"gno.land/r/test/persisted9.Person"`)
		assert.Contains(t, res, `/gno.PointerValue`)
		assert.Contains(t, res, `/gno.RefValue`)
	})

	t.Run("persisted_nil_pointer", func(t *testing.T) {
		pkgPath := "gno.land/r/test/persisted10"
		pkgBody := `package persisted10

type Data struct {
	Value int
}

var ptr *Data

func GetPtr() *Data {
	return ptr
}`

		files := []*std.MemFile{
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
			{Name: "nil.gno", Body: pkgBody},
		}

		msg := NewMsgAddPackage(addr, pkgPath, files)
		err := env.vmk.AddPackage(ctx, msg)
		require.NoError(t, err)
		env.vmk.CommitGnoTransactionStore(ctx)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetPtr()")
		require.NoError(t, err)

		// Verify Amino format for nil pointer: PointerType, no V field (amino omits nil)
		assert.Contains(t, res, `/gno.PointerType`)
		assert.Contains(t, res, `"ID":"gno.land/r/test/persisted10.Data"`)
		// Nil pointer: V is omitted by amino, not "V":null
		assert.NotContains(t, res, `"V":`)
	})

	// Regression test: nil pointer in struct field should not panic
	// This tests the fix for pv.TV == nil check in jsonValueSimple
	t.Run("persisted_struct_with_nil_pointer_field", func(t *testing.T) {
		pkgPath := "gno.land/r/test/persisted11"
		pkgBody := `package persisted11

type Child struct {
	Value int
}

type Parent struct {
	Name  string
	Child *Child
}

var parent *Parent

func init() {
	parent = &Parent{Name: "test", Child: nil}
}

func GetParent() *Parent {
	return parent
}`

		files := []*std.MemFile{
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
			{Name: "parent.gno", Body: pkgBody},
		}

		msg := NewMsgAddPackage(addr, pkgPath, files)
		err := env.vmk.AddPackage(ctx, msg)
		require.NoError(t, err)
		env.vmk.CommitGnoTransactionStore(ctx)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetParent()")
		require.NoError(t, err)

		// Verify Amino format: PointerType wrapping RefType
		assert.Contains(t, res, `/gno.PointerType`)
		assert.Contains(t, res, `"ID":"gno.land/r/test/persisted11.Parent"`)
		assert.Contains(t, res, `/gno.PointerValue`)
		assert.Contains(t, res, `/gno.RefValue`)
	})

	// Regression test: persisted slice with RefValue base should not panic
	// This tests the fix for passing m.Store instead of nil to GetElementPointer
	t.Run("persisted_slice_of_primitives", func(t *testing.T) {
		pkgPath := "gno.land/r/test/persisted12"
		pkgBody := `package persisted12

var numbers []int

func init() {
	numbers = []int{10, 20, 30, 40, 50}
}

func GetNumbers() []int {
	return numbers
}`

		files := []*std.MemFile{
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
			{Name: "numbers.gno", Body: pkgBody},
		}

		msg := NewMsgAddPackage(addr, pkgPath, files)
		err := env.vmk.AddPackage(ctx, msg)
		require.NoError(t, err)
		env.vmk.CommitGnoTransactionStore(ctx)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetNumbers()")
		require.NoError(t, err)

		// Verify Amino format for persisted slice
		assert.Contains(t, res, `/gno.SliceType`)
		assert.Contains(t, res, `/gno.SliceValue`)
		assert.Contains(t, res, `/gno.RefValue`)
	})

	// Regression test: persisted slice of structs with RefValue base
	t.Run("persisted_slice_of_structs", func(t *testing.T) {
		pkgPath := "gno.land/r/test/persisted13"
		pkgBody := `package persisted13

type Item struct {
	ID   int
	Name string
}

var items []Item

func init() {
	items = []Item{
		{ID: 1, Name: "first"},
		{ID: 2, Name: "second"},
	}
}

func GetItems() []Item {
	return items
}`

		files := []*std.MemFile{
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
			{Name: "items.gno", Body: pkgBody},
		}

		msg := NewMsgAddPackage(addr, pkgPath, files)
		err := env.vmk.AddPackage(ctx, msg)
		require.NoError(t, err)
		env.vmk.CommitGnoTransactionStore(ctx)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetItems()")
		require.NoError(t, err)

		// Verify Amino format for slice of structs
		assert.Contains(t, res, `/gno.SliceType`)
		assert.Contains(t, res, `"ID":"gno.land/r/test/persisted13.Item"`)
		assert.Contains(t, res, `/gno.SliceValue`)
		assert.Contains(t, res, `/gno.RefValue`)
	})

	// Regression test: deeply nested persisted struct with nil pointers at various levels
	t.Run("persisted_nested_with_nil_pointers", func(t *testing.T) {
		pkgPath := "gno.land/r/test/persisted14"
		pkgBody := `package persisted14

type Level3 struct {
	Data string
}

type Level2 struct {
	L3  *Level3
	Nil *Level3
}

type Level1 struct {
	L2 *Level2
}

var root *Level1

func init() {
	root = &Level1{
		L2: &Level2{
			L3:  &Level3{Data: "deep"},
			Nil: nil,
		},
	}
}

func GetRoot() *Level1 {
	return root
}`

		files := []*std.MemFile{
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
			{Name: "nested.gno", Body: pkgBody},
		}

		msg := NewMsgAddPackage(addr, pkgPath, files)
		err := env.vmk.AddPackage(ctx, msg)
		require.NoError(t, err)
		env.vmk.CommitGnoTransactionStore(ctx)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetRoot()")
		require.NoError(t, err)

		// Verify Amino format: PointerType wrapping RefType
		assert.Contains(t, res, `/gno.PointerType`)
		assert.Contains(t, res, `"ID":"gno.land/r/test/persisted14.Level1"`)
		assert.Contains(t, res, `/gno.PointerValue`)
		assert.Contains(t, res, `/gno.RefValue`)
		// ObjectID present for fetching the object
		assert.Contains(t, res, `"ObjectID":"`)
	})
}

// TestVMKeeperEvalJSONError verifies that QueryEvalJSON populates the
// top-level "@error" field when the evaluated expression returns a non-nil
// value that implements the error interface.
//
// Both an ephemeral error (constructed at query time) and a persisted error
// value must have their .Error() string extracted into the @error field, so
// clients don't have to perform a second round-trip to decode the message.
func TestVMKeeperEvalJSONError(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(20000000)))

	t.Run("ephemeral_error", func(t *testing.T) {
		pkgPath := "gno.land/r/test/ephemerr"
		pkgBody := `package ephemerr

type MyErr struct{ Msg string }

func (e *MyErr) Error() string { return e.Msg }

func GetError() error { return &MyErr{Msg: "boom"} }`

		files := []*std.MemFile{
			{Name: "a.gno", Body: pkgBody},
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		}
		msg := NewMsgAddPackage(addr, pkgPath, files)
		require.NoError(t, env.vmk.AddPackage(ctx, msg))
		env.vmk.CommitGnoTransactionStore(ctx)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetError()")
		require.NoError(t, err)

		assert.Contains(t, res, `"@error":"boom"`,
			"ephemeral error should have its .Error() extracted into @error; got: %s", res)
	})

	t.Run("persisted_error", func(t *testing.T) {
		pkgPath := "gno.land/r/test/persisterr"
		pkgBody := `package persisterr

type CustomError struct {
	Code    int
	Message string
}

func (e *CustomError) Error() string { return e.Message }

var lastError *CustomError

func init() {
	lastError = &CustomError{Code: 404, Message: "not found"}
}

func GetError() error { return lastError }`

		files := []*std.MemFile{
			{Name: "a.gno", Body: pkgBody},
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		}
		msg := NewMsgAddPackage(addr, pkgPath, files)
		require.NoError(t, env.vmk.AddPackage(ctx, msg))
		env.vmk.CommitGnoTransactionStore(ctx)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetError()")
		require.NoError(t, err)

		assert.Contains(t, res, `"@error":"not found"`,
			"persisted error should have its .Error() extracted into @error; got: %s", res)
	})

	t.Run("nil_error_no_field", func(t *testing.T) {
		pkgPath := "gno.land/r/test/nilerr"
		pkgBody := `package nilerr
func GetError() error { return nil }`

		files := []*std.MemFile{
			{Name: "a.gno", Body: pkgBody},
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		}
		msg := NewMsgAddPackage(addr, pkgPath, files)
		require.NoError(t, env.vmk.AddPackage(ctx, msg))
		env.vmk.CommitGnoTransactionStore(ctx)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetError()")
		require.NoError(t, err)

		assert.NotContains(t, res, `"@error"`,
			"nil error should not produce an @error field; got: %s", res)
	})

	t.Run("oog_in_error_method_fails_query", func(t *testing.T) {
		pkgPath := "gno.land/r/test/oogerror"
		pkgBody := `package oogerror

type BigErr struct{}

func (e *BigErr) Error() string {
	// Consume a lot of gas to try to exhaust the per-query meter.
	s := ""
	for i := 0; i < 1000000; i++ {
		s += "x"
	}
	return s
}

func GetError() error { return &BigErr{} }`

		files := []*std.MemFile{
			{Name: "a.gno", Body: pkgBody},
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		}
		msg := NewMsgAddPackage(addr, pkgPath, files)
		require.NoError(t, env.vmk.AddPackage(ctx, msg))
		env.vmk.CommitGnoTransactionStore(ctx)

		_, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetError()")
		var oog types.OutOfGasError
		require.ErrorAs(t, err, &oog)
	})

	t.Run("oog_in_nested_panic_error_fails_query", func(t *testing.T) {
		// Error() panics with a value whose own Error() runs out of gas. The
		// panic renderer recovers that out-of-gas and raises an
		// UnhandledPanicError, so only the meter shows the budget ran out.
		pkgPath := "gno.land/r/test/nestedoogerror"
		pkgBody := `package nestedoogerror

type Inner struct{}

func (Inner) Error() string {
	for {
	}
}

type Outer struct{}

func (Outer) Error() string { panic(Inner{}) }

func GetError() error { return Outer{} }`

		files := []*std.MemFile{
			{Name: "a.gno", Body: pkgBody},
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		}
		msg := NewMsgAddPackage(addr, pkgPath, files)
		require.NoError(t, env.vmk.AddPackage(ctx, msg))
		env.vmk.CommitGnoTransactionStore(ctx)

		_, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetError()")
		var oog types.OutOfGasError
		require.ErrorAs(t, err, &oog)
	})

	t.Run("typed_nil_error_graceful_degrade", func(t *testing.T) {
		// A non-nil error interface wrapping a typed-nil concrete pointer:
		//   var e *MyErr = nil; return e
		// tv.ImplError(gm) is true (static type satisfies error), so
		// tryGetError invokes .Error() — which nil-derefs the receiver.
		// The defer-recover in tryGetError must catch the panic and
		// gracefully degrade: no @error field, no process crash.
		pkgPath := "gno.land/r/test/typednil"
		pkgBody := `package typednil

type MyErr struct{ Msg string }

func (e *MyErr) Error() string { return e.Msg } // panics on nil receiver

func GetError() error {
	var e *MyErr = nil
	return e
}`

		files := []*std.MemFile{
			{Name: "a.gno", Body: pkgBody},
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		}
		msg := NewMsgAddPackage(addr, pkgPath, files)
		require.NoError(t, env.vmk.AddPackage(ctx, msg))
		env.vmk.CommitGnoTransactionStore(ctx)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetError()")
		require.NoError(t, err, "typed-nil error must not crash the handler")
		assert.Contains(t, res, `"results":`,
			"results must still be present even when .Error() panics")
		assert.NotContains(t, res, `"@error"`,
			"typed-nil .Error() panic should graceful-degrade, not surface as @error; got: %s", res)
	})
}

// TestDoRecoverQueryNoMachine exercises the panic-recovery helper added for
// QueryObjectJSON / QueryObjectBinary paths, covering every branch of the
// recover logic: non-error panic, error panic (non-OOG), OOG panic, and the
// two no-panic cases (preserves existing err, preserves nil err).
//
// Note on wrap message visibility: tm2/pkg/errors.Wrapf stores the format
// string as a trace entry on the returned *cmnError. The trace appears in
// fmt.Sprintf("%+v", err) but NOT in err.Error(), which surfaces only the
// inner cause. Tests accordingly check the cause in Error() and the prefix
// in %+v.
func TestDoRecoverQueryNoMachine(t *testing.T) {
	t.Run("string_panic_wraps_as_vm_panic", func(t *testing.T) {
		var err error
		func() {
			defer doRecoverQueryNoMachine(&err)
			panic("synthetic failure")
		}()
		require.Error(t, err)
		// Error() surfaces the cause (fmt.Errorf of the raw panic value).
		assert.Contains(t, err.Error(), "synthetic failure")
		// The full format includes the "VM panic:" trace + stacktrace.
		full := fmt.Sprintf("%+v", err)
		assert.Contains(t, full, "VM panic:",
			"wrap trace should appear in verbose format; got: %s", full)
		assert.Contains(t, full, "Stacktrace:",
			"wrap trace should reference Stacktrace label; got: %s", full)
	})

	t.Run("error_panic_wraps_as_vm_panic", func(t *testing.T) {
		var err error
		func() {
			defer doRecoverQueryNoMachine(&err)
			panic(errors.New("boom"))
		}()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "boom")
		full := fmt.Sprintf("%+v", err)
		assert.Contains(t, full, "VM panic:", "got: %s", full)
	})

	t.Run("oog_surfaces_bare_not_wrapped", func(t *testing.T) {
		var err error
		func() {
			defer doRecoverQueryNoMachine(&err)
			panic(types.OutOfGasError{Descriptor: "test"})
		}()
		require.Error(t, err)
		// OOG is assigned directly (*e = oog), not routed through Wrapf.
		// The concrete type must still be OutOfGasError.
		var oog types.OutOfGasError
		require.True(t, errors.As(err, &oog),
			"OOG must surface as bare OutOfGasError, not wrapped; got: %v", err)
		// And the verbose format must NOT carry the VM panic trace.
		assert.NotContains(t, fmt.Sprintf("%+v", err), "VM panic:",
			"OOG must not be wrapped with the VM panic trace")
	})

	t.Run("no_panic_preserves_existing_err", func(t *testing.T) {
		err := errors.New("original")
		func() {
			defer doRecoverQueryNoMachine(&err)
		}()
		require.Error(t, err)
		assert.Equal(t, "original", err.Error())
	})

	t.Run("no_panic_preserves_nil_err", func(t *testing.T) {
		var err error
		func() {
			defer doRecoverQueryNoMachine(&err)
		}()
		assert.NoError(t, err)
	})
}

// TestVMKeeperNestedObjectTraversal tests that nested persisted objects
// can be traversed by querying ObjectIDs returned in RefValue fields.
// This verifies the object graph can be explored via qeval + qobject queries.
//
// The object graph structure for nested pointers is:
//
//	HeapItemValue (for *L1) -> StructValue (L1) -> HeapItemValue (for *L2) -> StructValue (L2) -> ...
//
// Each pointer field is wrapped in a HeapItemValue, and the actual struct is a separate object.
// So traversal requires following the RefValue chain through each wrapper.
func TestVMKeeperNestedObjectTraversal(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(20000000)))

	// Create realm with 3-level nested structure: L1 -> L2 -> L3
	pkgPath := "gno.land/r/test/nested"
	pkgBody := `package nested

type L3 struct {
	Value string
}

type L2 struct {
	Name string
	L3   *L3
}

type L1 struct {
	ID int
	L2 *L2
}

var root *L1

func init() {
	root = &L1{
		ID: 1,
		L2: &L2{
			Name: "level2",
			L3: &L3{
				Value: "deepest",
			},
		},
	}
}

func GetRoot() *L1 {
	return root
}`

	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "nested.gno", Body: pkgBody},
	}

	msg := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg)
	require.NoError(t, err)
	env.vmk.CommitGnoTransactionStore(ctx)

	// Step 1: Query via qeval to get root pointer's ObjectID
	// qeval returns Amino JSON format consistent with qobject
	res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetRoot()")
	require.NoError(t, err)
	t.Logf("Step 1 - qeval GetRoot():\n%s\n", res)

	// Extract the ObjectID from the PointerValue's RefValue Base
	oid := extractNestedRefValueObjectID(t, res)
	require.NotEmpty(t, oid, "Should have ObjectID for *L1 HeapItemValue")

	// Step 2: Query the HeapItemValue for *L1 (pure Amino: no auto-unwrapping)
	res, err = env.vmk.QueryObjectJSON(env.ctx, oid)
	require.NoError(t, err)
	t.Logf("Step 2 - HeapItemValue for *L1:\n%s\n", res)
	assert.Contains(t, res, `/gno.HeapItemValue`)

	// HeapItemValue contains a TypedValue with RefValue pointing to the StructValue
	oid = extractNestedRefValueObjectID(t, res)
	require.NotEmpty(t, oid, "Should have ObjectID for L1 StructValue")

	// Step 3: Query L1 StructValue
	res, err = env.vmk.QueryObjectJSON(env.ctx, oid)
	require.NoError(t, err)
	t.Logf("Step 3 - L1 StructValue:\n%s\n", res)
	assert.Contains(t, res, `/gno.StructValue`)
	assert.Contains(t, res, `"Fields"`)

	// Extract ObjectID for *L2 field's HeapItemValue
	oid = extractNestedRefValueObjectID(t, res)
	require.NotEmpty(t, oid, "Should have ObjectID for *L2 HeapItemValue")

	// Step 4: Query *L2 HeapItemValue
	res, err = env.vmk.QueryObjectJSON(env.ctx, oid)
	require.NoError(t, err)
	t.Logf("Step 4 - HeapItemValue for *L2:\n%s\n", res)

	// Follow to L2 StructValue
	oid = extractNestedRefValueObjectID(t, res)
	require.NotEmpty(t, oid, "Should have ObjectID for L2 StructValue")

	// Step 5: Query L2 StructValue
	res, err = env.vmk.QueryObjectJSON(env.ctx, oid)
	require.NoError(t, err)
	t.Logf("Step 5 - L2 StructValue:\n%s\n", res)
	assert.Contains(t, res, `/gno.StructValue`)

	// Follow to *L3 HeapItemValue
	oid = extractNestedRefValueObjectID(t, res)
	require.NotEmpty(t, oid, "Should have ObjectID for *L3 HeapItemValue")

	// Step 6: Query *L3 HeapItemValue
	res, err = env.vmk.QueryObjectJSON(env.ctx, oid)
	require.NoError(t, err)
	t.Logf("Step 6 - HeapItemValue for *L3:\n%s\n", res)

	// Follow to L3 StructValue
	oid = extractNestedRefValueObjectID(t, res)
	require.NotEmpty(t, oid, "Should have ObjectID for L3 StructValue")

	// Step 7: Query L3 StructValue (final)
	res, err = env.vmk.QueryObjectJSON(env.ctx, oid)
	require.NoError(t, err)
	t.Logf("Step 7 - L3 StructValue (final):\n%s\n", res)
	assert.Contains(t, res, `/gno.StructValue`)

	t.Log("Successfully traversed nested object graph from L1 -> L2 -> L3!")
	t.Log("Pure Amino format: 7 steps (HeapItemValue -> StructValue alternating)")
}

// deployJSONTestPkg deploys a single-file package for contract/edge-case tests.
func deployJSONTestPkg(t *testing.T, env testEnv, ctx sdk.Context, addr crypto.Address, pkgPath, body string) {
	t.Helper()
	files := []*std.MemFile{
		{Name: "a.gno", Body: body},
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
	}
	msg := NewMsgAddPackage(addr, pkgPath, files)
	require.NoError(t, env.vmk.AddPackage(ctx, msg))
	env.vmk.CommitGnoTransactionStore(ctx)
}

// TestVMKeeperJSONContract anchors the ADR-002 design decisions in regression
// tests. Each subtest asserts a specific contract the ADR documents, so future
// refactors cannot silently change the wire shape.
func TestVMKeeperJSONContract(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)

	t.Run("map_nonstring_keys_tuple_shape", func(t *testing.T) {
		// Contract: maps serialize as an ordered MapList of {Key, Value}
		// tuples, never as a JSON object (ADR §"Map Encoding"). Use an
		// ephemeral (query-time-constructed) map so the full structure
		// appears inline instead of as a RefValue.
		pkgPath := "gno.land/r/contract/mapint"
		deployJSONTestPkg(t, env, ctx, addr, pkgPath, `package mapint
func GetMap() map[int]string {
	return map[int]string{1: "one", 2: "two"}
}`)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetMap()")
		require.NoError(t, err)

		// MapValue wrapper present with a nested List of {Key, Value} pairs.
		assert.Contains(t, res, `"@type":"/gno.MapType"`)
		assert.Contains(t, res, `"@type":"/gno.MapValue"`)
		// {Key, Value} tuple shape — each entry has both keys.
		assert.Contains(t, res, `"Key":{`)
		assert.Contains(t, res, `"Value":{`)
		// The keys are int (PrimitiveType/32), encoded in N — not as JSON
		// object keys. One amino/base64 int-key form:
		assert.Contains(t, res, `"Key":{"T":{"@type":"/gno.PrimitiveType","value":"32"}`,
			"int keys must appear as typed Key fields, not as JSON object keys")
		// Values "one" and "two" are present as StringValues.
		assert.Contains(t, res, `"one"`)
		assert.Contains(t, res, `"two"`)
		// Must NOT be shaped as a JSON object with stringified numeric keys.
		assert.NotContains(t, res, `"1":"one"`)
		assert.NotContains(t, res, `"2":"two"`)
	})

	t.Run("unexported_fields_are_emitted", func(t *testing.T) {
		// Contract: all struct fields, including unexported, appear in the
		// output (ADR §"Visibility of Unexported Fields"). Chain state is
		// already public; hiding unexported fields would be misleading.
		pkgPath := "gno.land/r/contract/unexported"
		deployJSONTestPkg(t, env, ctx, addr, pkgPath, `package unexported
type Person struct {
	Name   string
	secret string
}
func New() Person { return Person{Name: "alice", secret: "shh"} }`)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "New()")
		require.NoError(t, err)

		// Both the exported and unexported field values must appear.
		assert.Contains(t, res, `"alice"`)
		assert.Contains(t, res, `"shh"`)
	})

	t.Run("qobject_single_hop_resolution", func(t *testing.T) {
		// Contract: qobject_json returns the target object inline but any
		// nested persisted Object stays as a RefValue — it is never
		// recursively expanded (ADR §"Single-Hop Object Resolution"). This
		// keeps per-query cost proportional to a single persisted blob.
		//
		// gno persists a `*Outer` as a chain of HeapItemValues, each its
		// own persisted object. Qeval returns the outermost HeapItemValue's
		// ObjectID. Fetching it must yield the HeapItemValue wrapper with a
		// RefValue pointing onward — the wrapped StructValue must NOT be
		// inlined in the same response.
		pkgPath := "gno.land/r/contract/singlehop"
		deployJSONTestPkg(t, env, ctx, addr, pkgPath, `package singlehop
type Inner struct { V int }
type Outer struct { Next *Inner }

var inner *Inner
var outer *Outer

func init() {
	inner = &Inner{V: 42}
	outer = &Outer{Next: inner}
}
func GetOuter() *Outer { return outer }`)

		evalRes, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetOuter()")
		require.NoError(t, err)
		hivOID := extractNestedRefValueObjectID(t, evalRes)
		require.NotEmpty(t, hivOID)

		objRes, err := env.vmk.QueryObjectJSON(env.ctx, hivOID)
		require.NoError(t, err)

		// The HeapItemValue's inner TypedValue.V must be a RefValue —
		// proving the nested Outer struct was NOT recursively inlined.
		assert.Contains(t, objRes, `"@type":"/gno.HeapItemValue"`)
		assert.Contains(t, objRes, `"@type":"/gno.RefValue"`,
			"single-hop: inner value must be a RefValue, not the expanded Outer struct")
		assert.NotContains(t, objRes, `"@type":"/gno.StructValue"`,
			"single-hop: Outer's StructValue body must NOT appear in this response. Got: %s", objRes)
		// And definitely not Inner's "V":42 content (which is two hops away).
		assert.NotContains(t, objRes, `"Fields":[{"T":{"@type":"/gno.PrimitiveType"`,
			"single-hop: Inner's primitive field data must NOT appear")
	})

	t.Run("qobject_binary_amino_roundtrip", func(t *testing.T) {
		// Contract: qobject_binary returns Amino-encoded bytes that a client
		// sharing the node's type registry can decode back into a gno Value
		// (ADR §"Amino Type Registry for qobject_binary"). The roundtrip
		// proves: (a) type registration is complete for the kinds produced
		// by ExportObject, and (b) single-hop semantics hold in binary too.
		pkgPath := "gno.land/r/contract/binary"
		deployJSONTestPkg(t, env, ctx, addr, pkgPath, `package binary
type Item struct {
	Name  string
	Count int
}
var item = &Item{Name: "widget", Count: 7}
func GetItem() *Item { return item }`)

		evalRes, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "GetItem()")
		require.NoError(t, err)
		itemOID := extractNestedRefValueObjectID(t, evalRes)
		require.NotEmpty(t, itemOID)

		binRes, err := env.vmk.QueryObjectBinary(env.ctx, itemOID)
		require.NoError(t, err)
		require.NotEmpty(t, binRes)

		// Decode through the shared amino registry.
		var decoded gnolang.Value
		require.NoError(t, amino.UnmarshalAny(binRes, &decoded),
			"binary output must decode through the shared amino registry")

		// The wrapping HeapItemValue must carry the queried ObjectID and
		// its inner TypedValue must hold a RefValue (single-hop in binary).
		hiv, ok := decoded.(*gnolang.HeapItemValue)
		require.True(t, ok, "expected *HeapItemValue, got %T", decoded)
		assert.Equal(t, itemOID, hiv.GetObjectID().String(),
			"decoded HeapItemValue must carry the queried ObjectID")
		_, isRef := hiv.Value.V.(gnolang.RefValue)
		assert.True(t, isRef,
			"single-hop: decoded inner value must be RefValue, got %T", hiv.Value.V)
	})
}

// TestVMKeeperJSONEdgeCases exercises corners the reviewer flagged as
// undertested: OOG, numeric extremes, nil-vs-empty collections.
func TestVMKeeperJSONEdgeCases(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)

	t.Run("qeval_json_oog_infinite_loop", func(t *testing.T) {
		// An expression that loops forever must exhaust the query gas budget and surface
		// as an OutOfGasError, not panic through the ABCI handler.
		pkgPath := "gno.land/r/edge/oogloop"
		deployJSONTestPkg(t, env, ctx, addr, pkgPath, `package oogloop
func Loop() int { for {} }`)

		_, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "Loop()")
		require.Error(t, err, "infinite loop must return an error, not hang or crash")
		assert.Contains(t, err.Error(), "out of gas",
			"expected out-of-gas error, got: %v", err)
	})

	t.Run("qobject_json_malformed_oid", func(t *testing.T) {
		// Malformed ObjectID must surface as a structured error, not panic.
		_, err := env.vmk.QueryObjectJSON(env.ctx, "not-a-valid-oid")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid")
	})

	t.Run("qobject_json_unknown_oid", func(t *testing.T) {
		// Well-formed but nonexistent ObjectID → structured not-found error.
		_, err := env.vmk.QueryObjectJSON(env.ctx,
			"0000000000000000000000000000000000000000:999")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found")
	})

	t.Run("int64_extremes", func(t *testing.T) {
		// int64 min/max survive the spec's base64-in-N encoding.
		pkgPath := "gno.land/r/edge/int64ext"
		deployJSONTestPkg(t, env, ctx, addr, pkgPath, `package int64ext
func Max() int64 { return 9223372036854775807 }
func Min() int64 { return -9223372036854775808 }`)

		resMax, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "Max()")
		require.NoError(t, err)
		// int64 max = 0x7FFFFFFFFFFFFFFF, little-endian = FF FF FF FF FF FF FF 7F
		// base64 of that = /////////38=
		assert.Contains(t, resMax, `"N":"/////////38="`,
			"int64 max must encode as little-endian base64; got: %s", resMax)

		resMin, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "Min()")
		require.NoError(t, err)
		// int64 min = 0x8000000000000000, little-endian = 00 00 00 00 00 00 00 80
		// base64 of that = AAAAAAAAAIA=
		assert.Contains(t, resMin, `"N":"AAAAAAAAAIA="`,
			"int64 min must encode as little-endian base64; got: %s", resMin)
	})

	t.Run("nil_vs_empty_slice", func(t *testing.T) {
		// nil slice and empty slice must be distinguishable in output.
		pkgPath := "gno.land/r/edge/nilslice"
		deployJSONTestPkg(t, env, ctx, addr, pkgPath, `package nilslice
func Nil() []int { return nil }
func Empty() []int { return []int{} }`)

		resNil, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "Nil()")
		require.NoError(t, err)
		resEmpty, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "Empty()")
		require.NoError(t, err)

		// A nil slice has no V field (amino omitempty); empty has a
		// SliceValue with Length "0".
		assert.NotContains(t, resNil, `"@type":"/gno.SliceValue"`,
			"nil slice should not carry a SliceValue; got: %s", resNil)
		assert.Contains(t, resEmpty, `"@type":"/gno.SliceValue"`,
			"empty slice must carry a SliceValue; got: %s", resEmpty)
		assert.Contains(t, resEmpty, `"Length":"0"`)
	})

	t.Run("empty_map", func(t *testing.T) {
		// Empty map round-trips as a MapValue with an empty list.
		pkgPath := "gno.land/r/edge/emptymap"
		deployJSONTestPkg(t, env, ctx, addr, pkgPath, `package emptymap
func M() map[string]int { return map[string]int{} }`)

		res, err := env.vmk.QueryEvalJSON(env.ctx, pkgPath, "M()")
		require.NoError(t, err)
		assert.Contains(t, res, `"@type":"/gno.MapValue"`)
		// No MapListItem entries.
		assert.NotContains(t, res, `"@type":"/gno.MapListItem"`,
			"empty map should have no MapListItem entries; got: %s", res)
	})
}

// extractNestedRefValueObjectID extracts the first nested ObjectID from a JSON response.
// Works with both qeval format ({"results":[...]}) and qobject format ({"objectid":"...","value":{...}}).
// This finds the first RefValue.ObjectID that appears in the content (Amino format).
func extractNestedRefValueObjectID(t *testing.T, jsonStr string) string {
	t.Helper()

	// For qobject responses, skip past the wrapper "objectid" and "value" fields
	// For qeval responses, we just search in "results"
	searchFrom := jsonStr

	// If it's a qobject response with "value" wrapper, skip to that section
	valuePattern := `"value":`
	if valueIdx := strings.Index(jsonStr, valuePattern); valueIdx != -1 {
		searchFrom = jsonStr[valueIdx:]
	}

	// Look for RefValue's ObjectID (Amino format uses uppercase ObjectID)
	pattern := `"ObjectID":"`
	idx := strings.Index(searchFrom, pattern)
	if idx == -1 {
		return ""
	}

	start := idx + len(pattern)
	end := strings.Index(searchFrom[start:], `"`)
	if end == -1 {
		return ""
	}

	return searchFrom[start : start+end]
}

func TestQueryPkg(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("qpkg-test"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(10_000_000)))

	const pkgPath = "gno.land/r/test/qpkg"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{
			Name: "pkg.gno",
			Body: `package qpkg

type MyStruct struct {
	Name string
	Age  int
}

var (
	myInt    int    = 42
	myStr    string = "hello"
	myStruct MyStruct
)

func init() {
	myStruct = MyStruct{Name: "Alice", Age: 30}
}

func Render(path string) string { return "qpkg test" }
`,
		},
	}

	msg := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg)
	require.NoError(t, err)
	env.vmk.CommitGnoTransactionStore(ctx)

	// Query via qpkg
	res, err := env.vmk.QueryPkg(env.ctx, pkgPath)
	require.NoError(t, err)
	t.Logf("QueryPkg result:\n%s\n", res)

	// Verify it's valid JSON with names and values
	assert.Contains(t, res, `"names"`)
	assert.Contains(t, res, `"values"`)
	assert.Contains(t, res, `"myInt"`)
	assert.Contains(t, res, `"myStr"`)
	assert.Contains(t, res, `"myStruct"`)

	// Parse and verify structure
	var parsed struct {
		Names  []string          `json:"names"`
		Values []json.RawMessage `json:"values"`
	}
	err = json.Unmarshal([]byte(res), &parsed)
	require.NoError(t, err)
	assert.Equal(t, len(parsed.Names), len(parsed.Values))
	assert.Contains(t, parsed.Names, "myInt")
	assert.Contains(t, parsed.Names, "myStr")
	assert.Contains(t, parsed.Names, "myStruct")

	// Heap-allocated top-level vars must come through the unwrap as their
	// inner inline shape, not as the heap wrapper. Regression guard: PR
	// #5415 switched block.Values to store HeapItem cells via RefValue,
	// which silently broke our unwrap (it only handled *HeapItemValue
	// direct). Pin the inline contract so any future store-layout shift
	// fails here instead of silently rendering as Unknown.
	for i, name := range parsed.Names {
		v := string(parsed.Values[i])
		switch name {
		case "myInt":
			assert.Contains(t, v, `"@type":"/gno.PrimitiveType"`,
				"top-level int must serialize as inline PrimitiveType, got %s", v)
			assert.NotContains(t, v, `heapItemType`,
				"top-level int must not leak the heap wrapper, got %s", v)
		case "myStr":
			assert.Contains(t, v, `"@type":"/gno.StringValue"`,
				"top-level string must serialize as inline StringValue, got %s", v)
			assert.NotContains(t, v, `heapItemType`,
				"top-level string must not leak the heap wrapper, got %s", v)
		}
	}
}

func TestQueryPkgNotFound(t *testing.T) {
	env := setupTestEnv()

	_, err := env.vmk.QueryPkg(env.ctx, "gno.land/r/nonexistent/pkg")
	assert.Error(t, err)
}

func TestQueryType(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("qtype-test"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(10_000_000)))

	const pkgPath = "gno.land/r/test/qtype"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{
			Name: "types.gno",
			Body: `package qtype

type Board struct {
	Name    string
	Creator string
	Posts   int
}

var board Board

func init() {
	board = Board{Name: "general", Creator: "alice", Posts: 5}
}

func Render(path string) string { return "qtype test" }
`,
		},
	}

	msg := NewMsgAddPackage(addr, pkgPath, files)
	err := env.vmk.AddPackage(ctx, msg)
	require.NoError(t, err)
	env.vmk.CommitGnoTransactionStore(ctx)

	// Query type by TypeID
	tidStr := pkgPath + ".Board"
	res, err := env.vmk.QueryType(env.ctx, tidStr)
	require.NoError(t, err)
	t.Logf("QueryType result:\n%s\n", res)

	// Verify it contains the type definition with field names
	assert.Contains(t, res, `"typeid"`)
	assert.Contains(t, res, tidStr)
	assert.Contains(t, res, `"Name"`)
	assert.Contains(t, res, `"Creator"`)
	assert.Contains(t, res, `"Posts"`)
}

func TestQueryTypeNotFound(t *testing.T) {
	env := setupTestEnv()

	_, err := env.vmk.QueryType(env.ctx, "gno.land/r/nonexistent.FakeType")
	assert.Error(t, err)
}

// TestMarshalTypeJSON_ProducesValidJSONForControlCharNames — regression
// guard: Go's `%q` quoting emits Go-only escapes like \v that are invalid
// JSON. Jae's original PR fixed this for QueryObjectJSON by switching to
// json.Marshal (see keeper.go ~line 1454); the QueryType/marshalTypeJSON
// path must obey the same invariant.
func TestMarshalTypeJSON_ProducesValidJSONForControlCharNames(t *testing.T) {
	st := &gnolang.StructType{
		Fields: []gnolang.FieldType{
			{Name: gnolang.Name("foo\v"), Type: gnolang.IntType},
		},
	}
	var buf bytes.Buffer
	marshalTypeJSON(&buf, st, 0, 0)
	var v any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &v),
		"output must be valid JSON; got %q", buf.String())
}

// TestQueryType_EnvelopeValidJSON — TypeID with a control byte must
// still produce valid JSON at the envelope level. %q would emit `\v`
// (Go-only escape, invalid in JSON); json.Marshal emits ``.
func TestQueryType_EnvelopeValidJSON(t *testing.T) {
	tidStr := "gno.land/r/x\v.T" // control byte: %q would emit \v (invalid JSON)
	var buf bytes.Buffer
	marshalTypeJSON(&buf, gnolang.IntType, 0, 0)
	envelope := buildTypeJSONEnvelope(tidStr, buf.Bytes())
	var v any
	require.NoError(t, json.Unmarshal([]byte(envelope), &v),
		"envelope must be valid JSON; got %q", envelope)
}

// TestVMKeeperQueryEvalBignumGas pins the charge on big-number literal
// parsing as reached through the vm/qeval query path: a huge integer or float
// literal is parsed by big.Int.SetString / big.ParseFloat, which is O(n^2) in
// the digit count. The quadratic CPU charge in doOpEval makes such an
// expression exhaust the query gas budget before the parse runs, instead of
// billing ~84 gas for hundreds of ms of CPU; a small literal still evaluates.
// Chained shifts are charged in doOpShl and covered by
// TestPreprocessGas_BignumLiterals in gnovm/pkg/gnolang (fast and
// deterministic via a small gas meter).
func TestVMKeeperQueryEvalBignumGas(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(20000000)))

	pkgPath := "gno.land/r/test/bignumgas"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "x.gno", Body: "package bignumgas\n\nfunc Noop() {}\n"},
	}
	require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, pkgPath, files)))
	env.vmk.CommitGnoTransactionStore(ctx)

	// Positive control: a small literal still evaluates cleanly — the charge
	// must not OOG it, and the value must survive.
	res, err := env.vmk.QueryEval(env.ctx, pkgPath, "42")
	require.NoError(t, err)
	require.Contains(t, res, "42")

	// ~2M digits: the quadratic charge exceeds the query gas budget for both the
	// INT (OOG above ~1.23M digits) and FLOAT (~866K) slopes, so the parse
	// never runs.
	bigDigits := strings.Repeat("1", 2_000_000)

	tests := []struct {
		name string
		expr string
	}{
		{"huge_int_literal", bigDigits},
		{"huge_float_literal", bigDigits + ".0"},
		{"huge_float_exp", "1." + bigDigits + "e1"},
	}
	// Each OOGs inside chargeBigLitParse *before* SetString/ParseFloat runs, so
	// the subtests are fast (~ms); pre-fix the parse ran for seconds and then
	// succeeded. Removing the charge turns a fast failure into a slow one — the
	// ~2M-char literals below are intentional, not accidental bloat.
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, qerr := env.vmk.QueryEval(env.ctx, pkgPath, tc.expr)
			require.Error(t, qerr, "attack expression must exhaust gas, not evaluate")
			require.Contains(t, strings.ToLower(qerr.Error()), "gas")
		})
	}

	// An error naming a folded constant gives its bit length past the cap, so
	// a free query cannot make the node write out its digits.
	constant := "1" + strings.Repeat("<<10000", 100)
	_, qerr := env.vmk.QueryEval(env.ctx, pkgPath, "func() int { "+constant+" = 1; return 0 }()")
	require.ErrorContains(t, qerr, "cannot assign to (const (<bigint, bits=1000001> <untyped> bigint))")
}

// TestVMKeeperQueryEvalExtremeExponent pins qeval on literals near big.Float's 2^31 exponent limit.
func TestVMKeeperQueryEvalExtremeExponent(t *testing.T) {
	pkgPath := "gno.land/r/test/extremeexp"
	env := setupSizeGuardRealm(t, "addr1", pkgPath, "package extremeexp\n\nfunc Noop() {}\n")

	// The refusal comes before the integer is built: F.Int would allocate
	// 256 MB, which the gas meter does not charge.
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := env.vmk.QueryEval(env.ctx, pkgPath, "(1e646456992 << 0) % 7")
	runtime.ReadMemStats(&after)
	require.ErrorContains(t, err, "bigint overflows target kind")
	require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(16<<20))
	_, err = env.vmk.QueryEval(env.ctx, pkgPath, "int(1e-646456992)")
	require.ErrorContains(t, err, "cannot convert (const (1e-646456992 <untyped> bigdec)) to integer type")
}

// bigLitParseGas mirrors chargeBigLitParse: gas = (chars/10)^2 * slope / 10.
func bigLitParseGas(chars int, slope int64) int64 {
	d10 := int64(chars) / 10
	return d10 * d10 * slope / 10
}

// maxDeliverableLiteralDigits returns the longest run of digits that still fits
// an abci_query JSON-RPC envelope under the node's default MaxBodyBytes. The
// query payload is a []byte field, so encoding/json base64s it, costing ~4/3.
func maxDeliverableLiteralDigits(t *testing.T, pkgPath, suffix string) int {
	t.Helper()
	maxBody := rpcconfig.DefaultRPCConfig().MaxBodyBytes
	fits := func(digits int) bool {
		data := []byte(pkgPath + "." + strings.Repeat("9", digits) + suffix)
		body, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "abci_query",
			"params": map[string]any{
				"path": "vm/qeval", "data": data, "height": "0", "prove": false,
			},
		})
		require.NoError(t, err)
		return int64(len(body)) <= maxBody
	}
	lo, hi := 1, 2_000_000
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if fits(mid) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// TestVMKeeperQueryEvalBignumResidualCeiling pins the residual that the
// quadratic charge does NOT close under the default 3e9 query gas budget.
//
// Under that budget the charge only starts refusing decimal INT literals
// around 1.23M digits, well above the ~750K that fit in a default 1MB JSON-RPC
// body. No literal a node can receive is refused by gas alone, so the ceiling
// is MaxBodyBytes, not the query budget. The worst admitted payload is the
// FLOAT with a long fraction, not the INT (see OpCPUSlopeBigDecParse).
//
// Gas is asserted (deterministic, consensus-relevant); wall time is only
// reported, since CI timing is not a reliable assertion.
func TestVMKeeperQueryEvalBignumResidualCeiling(t *testing.T) {
	if testing.Short() {
		t.Skip("parses ~750K-digit literals for real")
	}

	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(20000000)))

	pkgPath := "gno.land/r/test/bignumceiling"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "x.gno", Body: "package bignumceiling\n\nfunc Noop() {}\n"},
	}
	require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, pkgPath, files)))
	env.vmk.CommitGnoTransactionStore(ctx)

	const budget = int64(DefaultQueryMaxGas)

	t.Run("charge_refuses_only_above_what_a_node_accepts", func(t *testing.T) {
		const searchBound = 4_000_000
		deliverable := maxDeliverableLiteralDigits(t, pkgPath, "")
		for _, sl := range []struct {
			name  string
			slope int64
		}{
			{"INT", gnolang.OpCPUSlopeBigIntSetString},
			{"FLOAT", gnolang.OpCPUSlopeBigDecParse},
		} {
			// Smallest literal length the charge actually refuses. bigLitParseGas
			// is monotonic in length, so a binary search is valid.
			refusedAt := sort.Search(searchBound, func(d int) bool {
				return bigLitParseGas(d, sl.slope) > budget
			})
			require.Less(t, refusedAt, searchBound,
				"%s: charge never refuses within the search bound: slope disabled, or the "+
					"bound is too low to locate the refusal point", sl.name)
			margin := float64(refusedAt) / float64(deliverable)
			t.Logf("%s (slope %d): deliverable max %d chars, charge first refuses at %d (margin %.3fx)",
				sl.name, sl.slope, deliverable, refusedAt, margin)
			require.Greater(t, refusedAt, deliverable,
				"%s: if the charge ever refuses at or below the deliverable size, this residual "+
					"is closed and this residual guard can go", sl.name)
		}
		// The FLOAT margin is the tight one (~1.15x vs ~1.63x for INT) because
		// FLOAT is charged at twice the slope. Guard it explicitly: lowering
		// OpCPUSlopeBigDecParse, or raising MaxBodyBytes, closes this gap.
		floatRefusedAt := sort.Search(searchBound, func(d int) bool {
			return bigLitParseGas(d, gnolang.OpCPUSlopeBigDecParse) > budget
		})
		require.Less(t, float64(floatRefusedAt)/float64(deliverable), 2.0,
			"FLOAT margin is expected to be tight; if it widened, the ADR table is stale")
	})

	for _, tc := range []struct {
		name    string
		suffix  string
		prefix  string
		slope   int64
		wantPct float64 // approximate share of the query budget
		// wantEvalOK: the payload not only parses but returns a value. True
		// only for FLOAT; a 750K-digit untyped bigint cannot be converted to a
		// concrete kind, so INT fails after the parse has already run.
		wantEvalOK bool
	}{
		{name: "int_at_deliverable_max", slope: gnolang.OpCPUSlopeBigIntSetString, wantPct: 37.5},
		{name: "float_frac_at_deliverable_max", prefix: "1.", slope: gnolang.OpCPUSlopeBigDecParse, wantPct: 75.0, wantEvalOK: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			digits := maxDeliverableLiteralDigits(t, pkgPath, tc.suffix)
			expr := tc.prefix + strings.Repeat("9", digits-len(tc.prefix)) + tc.suffix
			gas := bigLitParseGas(len(expr), tc.slope)

			require.Less(t, gas, budget,
				"the deliverable worst case is still admitted; if this flips, the residual is closed")
			pct := 100 * float64(gas) / float64(budget)
			require.InDelta(t, tc.wantPct, pct, 1.0,
				"share of the query budget moved (slope %d, MaxBodyBytes, or the budget changed). "+
					"If this is the reference-HW recalibration that machine.go's TODO(calibration) "+
					"asks for, update wantPct here and the residual table in the ADR together",
				tc.slope)

			start := time.Now()
			_, qerr := env.vmk.QueryEval(env.ctx, pkgPath, expr)
			elapsed := time.Since(start)

			// The claim under test is that gas does not refuse this, so the
			// parse actually runs. A later failure is fine and does not help
			// the node: the INT case parses in full and only then fails
			// converting an untyped bigint that large to a concrete kind
			// ("bigint overflows target kind"). The CPU is already spent.
			if tc.wantEvalOK {
				// The FLOAT case parses AND returns a value, so assert that
				// directly -- otherwise this subtest would assert nothing
				// beyond "did not panic".
				require.NoError(t, qerr, "frac-shaped FLOAT is expected to evaluate, not just parse")
			} else if qerr != nil {
				require.NotContains(t, strings.ToLower(qerr.Error()), "gas",
					"must not be refused by gas: %v", qerr)
			}
			t.Logf("%s: %d chars, %d gas (%.1f%% of the %d budget), %v of real CPU for one free query (post-parse err: %v)",
				tc.name, len(expr), gas, pct, budget, elapsed, qerr != nil)
		})
	}
}

// Genesis replay reproduces packages accepted before checkCopies existed.
func TestVMKeeperAddPackage_ReplayedCopies(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)

	const pkgPath = "gno.land/r/test/grid"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "grid.gno", Body: "package grid\n\ntype Board struct{ a, b, c, d, e, f, g, h struct{ x, y, z struct{ r, g int } } }\n"},
	}
	err := env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, pkgPath, files))
	require.Equal(t, TypeCheckError{}, tmerrors.Cause(err))
	assert.Contains(t, fmt.Sprintf("%#v", err), "declarations copy more than")

	replayCtx := ctx.WithValue(auth.GenesisReplayKey{}, true)
	require.NoError(t, env.vmk.AddPackage(replayCtx, NewMsgAddPackage(addr, pkgPath, files)))
}

// MsgRun runs init on one Machine and main on another: an object written by
// read-only code in init must still be refused when main stores it.
func TestVMKeeperRunInitReadOnlyWriteStoredInMain(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, addr))
	env.bankk.SetCoins(ctx, addr, initialBalance)

	for _, pkg := range []struct{ path, body string }{
		{"gno.land/p/s3run/lib", "package lib\n\ntype Box struct{ N int }\n"},
		{"gno.land/r/s3run/vic", `package vic

import "gno.land/p/s3run/lib"

var Saved *lib.Box

func StoreBox(cur realm, b *lib.Box) { Saved = b }
`},
	} {
		files := []*std.MemFile{
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkg.path)},
			{Name: "pkg.gno", Body: pkg.body},
		}
		require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, pkg.path, files)))
	}
	files := []*std.MemFile{{Name: "main.gno", Body: `package main

import (
	"gno.land/p/s3run/lib"
	"gno.land/r/s3run/vic"
)

var (
	dirtyBox = &lib.Box{N: 1}
	mutFn    = func(b *lib.Box) { b.N = 999 }
)

func init() { mutFn(dirtyBox) }

func main(cur realm) { vic.StoreBox(cross(cur), dirtyBox) }
`}}
	_, err := env.vmk.Run(ctx, NewMsgRun(addr, std.Coins{}, files))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "an object written by read-only code would be stored")
}

// A crossing call that returns a pointer to an object it just orphaned must
// still be able to render and dereference that object after the callee's
// realm finalization has deleted it from the store.
func TestVMKeeperCallReturnsOrphanedPointer(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
	addr := crypto.AddressFromPreimage([]byte("take-result"))
	env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, addr))
	env.bankk.SetCoins(ctx, addr, initialBalance)

	const pkgPath = "gno.land/r/test/take"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "take.gno", Body: `package take

type T struct{ N int }

var g, k = &T{N: 7}, &T{N: 11}

// Take returns a pointer and drops the realm's only reference to it.
func Take(cur realm) *T {
	p := g
	g = nil
	return p
}

// TakeK is Take for a second object, so a later tx can take it cross-realm.
func TakeK(cur realm) *T {
	p := k
	k = nil
	return p
}
`},
	}
	require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, pkgPath, files)))
	env.vmk.CommitGnoTransactionStore(ctx)

	ctx = env.vmk.MakeGnoTransactionStore(env.ctx)
	res, err := env.vmk.Call(ctx, NewMsgCall(addr, nil, pkgPath, "Take", nil))
	require.NoError(t, err)
	require.Contains(t, res, "(7 int)")
	env.vmk.CommitGnoTransactionStore(ctx)

	// The caller dereferences the pointer after the callee finalized.
	ctx = env.vmk.MakeGnoTransactionStore(env.ctx)
	run := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest("gno.land/e/" + addr.String() + "/run")},
		{Name: "main.gno", Body: `package main

import "gno.land/r/test/take"

func main(cur realm) {
	p := take.TakeK(cross(cur))
	println(p.N)
}
`},
	}
	res, err = env.vmk.Run(ctx, NewMsgRun(addr, nil, run))
	require.NoError(t, err)
	require.Equal(t, "11\n", res)
}

// The origin realm is never stored, held directly or inside a struct: each
// such write is refused and leaves the realm's storage where it was.
func TestVMKeeperNestedOriginRealmRefcount(t *testing.T) {
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
	addr := crypto.AddressFromPreimage([]byte("nested-origin"))
	env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, addr))
	env.bankk.SetCoins(ctx, addr, initialBalance)

	const pkgPath = "gno.land/r/test/nestedorigin"
	deployJSONTestPkg(t, env, ctx, addr, pkgPath, `package nestedorigin

type Rec struct{ R realm }

var (
	saved     realm
	a, b, box *Rec
	recs      []Rec
)

func Save(cur realm)   { saved = cur.Previous(); a = &Rec{R: saved} }
func Only(cur realm)   { a = &Rec{R: cur.Previous()} }
func Copy(cur realm)   { b = new(Rec); *b = *a }
func Append(cur realm) { recs = append(recs, *a) }
func Box(cur realm)    { box = &Rec{R: saved} }
func Unbox(cur realm)  { box.R = nil }
func Read(cur realm) string { return string(saved.Address()) }
func Clear(cur realm)  { saved = nil; a = nil; box = nil }
func Drop(cur realm)   { b = nil; recs = nil }
`)

	storage := func() string {
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
		s, err := env.vmk.QueryStorage(ctx, pkgPath)
		require.NoError(t, err)
		return s
	}
	before := storage()
	for _, fn := range []string{"Save", "Only"} {
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
		_, err := env.vmk.Call(ctx, NewMsgCall(addr, nil, pkgPath, fn, nil))
		require.ErrorContains(t, err, "cannot persist realm value", fn)
		require.Equal(t, before, storage(), fn)
	}
	for _, fn := range []string{"Clear", "Drop"} {
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
		_, err := env.vmk.Call(ctx, NewMsgCall(addr, nil, pkgPath, fn, nil))
		require.NoError(t, err, fn)
		env.vmk.CommitGnoTransactionStore(ctx)
	}
}
