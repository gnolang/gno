package vm

import (
	"fmt"
	"github.com/gnolang/gno/gno.land/pkg/gnoland/ugnot"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/std"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/store"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

const lazyPPV1 = `
var n int
func Get(cur realm) int { n++; return 1000 + n }
func Peek() int { return 1000 + n }
`

const lazyPPV2 = `
var n int
func Get(cur realm) int { n++; return 2000 + n }
func Peek() int { return 2000 + n }
`

// Restart while a private realm is at v1, redeploy v2 live, then query the
// v1 height: eager built v1 at boot, lazy never did; both must answer alike.
func TestLazyBlockNodesHistQueryAfterLiveRedeploy(t *testing.T) {
	const path = "gno.land/r/lz/pp"
	run := func(lazy, warm bool) []string {
		env, addr := advSetup(t)
		cms := env.ctx.MultiStore().(store.CommitMultiStore)
		cms.SetStoreOptions(storetypes.StoreOptions{PruningOptions: storetypes.NewPruningOptions(100, 0)})
		var out []string
		advTx(env, &out, "deploy v1", func(ctx sdk.Context) (string, error) {
			return "", env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, path, advPriv(path, "pp", lazyPPV1)))
		})
		advTx(env, &out, "call Get", func(ctx sdk.Context) (string, error) {
			return env.vmk.Call(ctx, NewMsgCall(addr, nil, path, "Get", nil))
		})
		v1 := cms.Commit().Version
		advRestart(env, lazy) // restart at v1
		out = nil
		if warm {
			advTx(env, &out, "call Get v1", func(ctx sdk.Context) (string, error) {
				return env.vmk.Call(ctx, NewMsgCall(addr, nil, path, "Get", nil))
			})
			v1 = cms.Commit().Version
		}
		advTx(env, &out, "redeploy v2", func(ctx sdk.Context) (string, error) {
			return "", env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, path, advPriv(path, "pp", lazyPPV2)))
		})
		cms.Commit()
		hist, release, err := cms.MultiImmutableCacheWrapWithVersion(v1)
		require.NoError(t, err)
		func() {
			defer func() {
				if r := recover(); r != nil {
					out = append(out, fmt.Sprintf("hist query PANIC: %.200v", r))
				}
			}()
			qctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithMultiStore(hist).WithGasMeter(store.NewGasMeter(DefaultQueryMaxGas)))
			res, err := env.vmk.QueryEval(qctx, path, "Peek()")
			es := fmt.Sprint(err)
			if len(es) > 200 {
				es = es[:200]
			}
			out = append(out, fmt.Sprintf("hist query res=%q err=%v", res, es))
		}()
		release()
		advTx(env, &out, "call Get v2", func(ctx sdk.Context) (string, error) {
			return env.vmk.Call(ctx, NewMsgCall(addr, nil, path, "Get", nil))
		})
		return out
	}
	for _, warm := range []bool{false, true} {
		eager := run(false, warm)
		lazy := run(true, warm)
		t.Logf("warm=%v\n eager=%q\n lazy =%q", warm, eager, lazy)
		if fmt.Sprint(eager) != fmt.Sprint(lazy) {
			t.Errorf("warm=%v: eager and lazy differ", warm)
		}
	}
}

// Before the first commit (LastCommitID version 0): deploy, use, redeploy and
// look up a missing package; eager and lazy must agree.
func TestLazyBlockNodesHeightZero(t *testing.T) {
	const path = "gno.land/r/lz/gz"
	run := func(lazy bool) []string {
		env := setupTestEnv()
		addr := crypto.AddressFromPreimage([]byte("lazy"))
		cms := env.ctx.MultiStore().(store.CommitMultiStore)
		env.vmk.LazySource = func() (store.MultiStore, func(), error) {
			return cms.MultiImmutableCacheWrapWithVersion(cms.LastCommitID().Version)
		}
		env.vmk.gnoStore = nil
		env.vmk.LazyBlockNodes = lazy
		ms := env.ctx.MultiStore().MultiCacheWrap()
		env.vmk.Initialize(log.NewNoopLogger(), ms)
		ms.MultiWrite()
		env.vmk.PopulateStdlibCache()
		var out []string
		out = append(out, fmt.Sprintf("lastCommit=%d", cms.LastCommitID().Version))
		advTx(env, &out, "fund", func(ctx sdk.Context) (string, error) {
			env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, addr))
			env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(100_000_000_000)))
			return "", nil
		})
		advTx(env, &out, "call missing", func(ctx sdk.Context) (string, error) {
			return env.vmk.Call(ctx, NewMsgCall(addr, nil, "gno.land/r/lz/nope", "Get", nil))
		})
		advTx(env, &out, "deploy", func(ctx sdk.Context) (string, error) {
			return "", env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, path, advPriv(path, "gz", lazyPPV1)))
		})
		advTx(env, &out, "call Get", func(ctx sdk.Context) (string, error) {
			return env.vmk.Call(ctx, NewMsgCall(addr, nil, path, "Get", nil))
		})
		advTx(env, &out, "eval missing", func(ctx sdk.Context) (string, error) {
			return env.vmk.QueryEval(ctx, "gno.land/r/lz/nope", "Peek()")
		})
		advTx(env, &out, "redeploy", func(ctx sdk.Context) (string, error) {
			return "", env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, path, advPriv(path, "gz", lazyPPV2)))
		})
		advTx(env, &out, "eval Peek", func(ctx sdk.Context) (string, error) {
			return env.vmk.QueryEval(ctx, path, "Peek()")
		})
		for i := range out {
			if len(out[i]) > 260 {
				out[i] = out[i][:260]
			}
		}
		return out
	}
	eager, lazy := run(false), run(true)
	for i := range eager {
		t.Logf("\n eager=%s\n lazy =%s", eager[i], lazy[i])
	}
	require.Equal(t, eager, lazy)
}
