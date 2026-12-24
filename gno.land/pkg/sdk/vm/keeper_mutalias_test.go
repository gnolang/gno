package vm

import (
	"testing"

	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/stretchr/testify/require"
)

// A library's exported `type MutRec = mut Rec` keeps its mut mark when the
// library is loaded from the store, so a realm importing it can deploy and write.
func TestVMKeeperMutAliasAcrossPackages(t *testing.T) {
	const libPath, vicPath = "gno.land/p/demo/mutalias", "gno.land/r/demo/mutaliasuser"
	lib := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModV3(libPath)},
		{Name: "mutalias.gno", Body: "package mutalias\n\ntype Rec map[string]int\n\ntype MutRec = mut Rec\n"},
	}
	vic := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModV3(vicPath)},
		{Name: "mutaliasuser.gno", Body: `package mutaliasuser

import "gno.land/p/demo/mutalias"

type wrap struct {
	rec mutalias.MutRec
}

var w = &wrap{rec: mutalias.Rec{}}

func Set(cur realm) int {
	w.rec["x"] = 1
	return len(w.rec)
}
`},
	}
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, addr))
	env.bankk.SetCoins(ctx, addr, initialBalance)
	require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, libPath, lib)))
	env.vmk.CommitGnoTransactionStore(ctx)
	ctx = env.vmk.MakeGnoTransactionStore(env.ctx)
	require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, vicPath, vic)))
	res, err := env.vmk.Call(ctx, NewMsgCall(addr, nil, vicPath, "Set", nil))
	require.NoError(t, err)
	require.Contains(t, res, "(1 int)")
}
