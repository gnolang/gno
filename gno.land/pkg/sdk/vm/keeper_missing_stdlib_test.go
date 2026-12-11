package vm

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/gnovm/stdlibs"
	bft "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	authm "github.com/gnolang/gno/tm2/pkg/sdk/auth"
	bankm "github.com/gnolang/gno/tm2/pkg/sdk/bank"
	pm "github.com/gnolang/gno/tm2/pkg/sdk/params"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store"
	storebptree "github.com/gnolang/gno/tm2/pkg/store/bptree"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
)

// A node restarted on state written before a stdlib existed must name it.
func TestInitializeMissingStdlib(t *testing.T) {
	db := memdb.NewMemDB()
	baseCapKey := store.NewStoreKey("baseCapKey")
	iavlCapKey := store.NewStoreKey("iavlCapKey")
	ms := store.NewCommitMultiStore(db)
	ms.MountStoreWithDB(baseCapKey, dbadapter.StoreConstructor, db)
	ms.MountStoreWithDB(iavlCapKey, storebptree.FastStoreConstructor, db)
	ms.LoadLatestVersion()
	ctx := sdk.NewContext(sdk.RunTxModeDeliver, ms, &bft.Header{ChainID: "test-chain-id", Height: 42}, log.NewNoopLogger())

	prmk := pm.NewParamsKeeper(iavlCapKey)
	acck := authm.NewAccountKeeper(iavlCapKey, prmk.ForModule(authm.ModuleName), std.ProtoBaseAccount, std.ProtoBaseSessionAccount)
	bankk := bankm.NewBankKeeper(acck, prmk.ForModule(bankm.ModuleName), iavlCapKey, []string{"ugnot"})
	vmk := NewVMKeeper(baseCapKey, iavlCapKey, acck, bankk, prmk)
	prmk.Register(authm.ModuleName, acck)
	prmk.Register(bankm.ModuleName, bankk)
	prmk.Register(ModuleName, vmk)
	vmk.SetParams(ctx, DefaultParams())

	// Genesis without the last stdlib, which no other stdlib imports.
	libs := stdlibs.InitOrder()
	missing := libs[len(libs)-1]
	mcw := ms.MultiCacheWrap()
	vmk.Initialize(log.NewNoopLogger(), mcw)
	stdlibCtx := vmk.MakeGnoTransactionStore(ctx.WithMultiStore(mcw))
	gs := vmk.getGnoTransactionStore(stdlibCtx)
	dir := filepath.Join("..", "..", "..", "..", "gnovm", "stdlibs")
	for _, lib := range libs[:len(libs)-1] {
		loadStdlibPackage(lib, dir, gs)
	}
	vmk.CommitGnoTransactionStore(stdlibCtx)
	mcw.MultiWrite()

	vmk.gnoStore = nil // restart
	want := fmt.Sprintf("stdlib %q missing from state: run the binary that wrote this state, or start from a new genesis", missing)
	require.PanicsWithError(t, want, func() {
		vmk.Initialize(log.NewNoopLogger(), ms.MultiCacheWrap())
	})
}
