package vm

import (
	"fmt"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/store"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

func lazyDeploy(t *testing.T, env testEnv, addr crypto.Address, pkgs []struct{ path, name, src string }) {
	t.Helper()
	for _, p := range pkgs {
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(store.NewGasMeter(DefaultQueryMaxGas)))
		require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, p.path, lazyPkg(p.path, p.name, p.src))))
		env.vmk.CommitGnoTransactionStore(ctx)
	}
}

// A rebuild's uncharged reads must not warm the tx's cache store, or the tx's
// own later reads of those keys become free.
func TestLazyBlockNodesGasCacheWarm(t *testing.T) {
	run := func(lazy bool) []string {
		env, addr := advSetup(t)
		lazyDeploy(t, env, addr, advPkgs)
		advRestart(env, lazy)
		var out []string
		advTx(env, &out, "use", func(ctx sdk.Context) (string, error) {
			return env.vmk.Call(ctx, NewMsgCall(addr, nil, "gno.land/r/lz/user", "Use", []string{"5"}))
		})
		advTx(env, &out, "use2", func(ctx sdk.Context) (string, error) {
			return env.vmk.Call(ctx, NewMsgCall(addr, nil, "gno.land/r/lz/user", "Use", []string{"6"}))
		})
		advTx(env, &out, "push", func(ctx sdk.Context) (string, error) {
			return env.vmk.Call(ctx, NewMsgCall(addr, nil, "gno.land/r/lz/st", "Push", []string{"6"}))
		})
		return out
	}
	eager, lazy := run(false), run(true)
	t.Logf("\n eager=%v\n lazy =%v", eager, lazy)
	require.Equal(t, eager, lazy)
}

// Same input with a gas limit eager runs out of: lazy must fail too.
func TestLazyBlockNodesGasCacheWarmOutOfGas(t *testing.T) {
	run := func(lazy bool) ([]string, string) {
		env, addr := advSetup(t)
		lazyDeploy(t, env, addr, advPkgs)
		advRestart(env, lazy)
		var out []string
		advTxGas(env, 8_000_000, &out, "use", func(ctx sdk.Context) (string, error) {
			return env.vmk.Call(ctx, NewMsgCall(addr, nil, "gno.land/r/lz/user", "Use", []string{"5"}))
		})
		return out, lazyStateHash(env)
	}
	eager, eh := run(false)
	lazy, lh := run(true)
	t.Logf("\n eager=%v %s\n lazy =%v %s", eager, eh[:16], lazy, lh[:16])
	require.Equal(t, eager, lazy)
	require.Equal(t, eh, lh)
}

// Later txs once every dependency is warm.
func TestLazyBlockNodesWarmThenDeploy(t *testing.T) {
	run := func(lazy bool) []string {
		env, addr := advSetup(t)
		lazyDeploy(t, env, addr, advPkgs)
		advRestart(env, lazy)
		var out []string
		call := func(pkg, fn string, args ...string) func(sdk.Context) (string, error) {
			return func(ctx sdk.Context) (string, error) {
				return env.vmk.Call(ctx, NewMsgCall(addr, nil, pkg, fn, args))
			}
		}
		runMsg := func(body string) func(sdk.Context) (string, error) {
			return func(ctx sdk.Context) (string, error) {
				return env.vmk.Run(ctx, NewMsgRun(addr, nil, lazyPkg("gno.land/e/"+addr.String()+"/run", "main", body)))
			}
		}
		runBody := `
import ("gno.land/p/lz/mid"; "gno.land/r/lz/st"; "gno.land/p/lz/base")
func main() { w := mid.New(9); var n base.Named = w.Id; println(w.Join(), n.String(), st.Sum(), st.Names(), base.Reg["a"]) }
`
		var warm []string
		advTx(env, &warm, "warm-use", call("gno.land/r/lz/user", "Use", "5"))
		advTx(env, &warm, "warm-run", runMsg(runBody))
		t.Logf("lazy=%v warm=%v", lazy, warm)
		advTx(env, &out, "use", call("gno.land/r/lz/user", "Use", "5"))
		advTx(env, &out, "run", runMsg(runBody))
		advTx(env, &out, "add", func(ctx sdk.Context) (string, error) {
			const path = "gno.land/r/lz/late"
			return "", env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, path, lazyPkg(path, "late", `
import ("gno.land/p/lz/mid"; "gno.land/p/lz/base")
type T struct{ mid.Wrap }
var v = T{*mid.New(7)}
var n base.Named = v.Id
func Get(cur realm) string { return v.Join() + n.String() }
`)))
		})
		advTx(env, &out, "late", call("gno.land/r/lz/late", "Get"))
		advTx(env, &out, "nopkg", call("gno.land/r/lz/nope", "X"))
		advTx(env, &out, "evalno", func(ctx sdk.Context) (string, error) { return env.vmk.QueryEval(ctx, "gno.land/r/lz/nope", "X()") })
		advTx(env, &out, "fail", call("gno.land/r/lz/st", "Fail", "3"))
		advTx(env, &out, "sum", func(ctx sdk.Context) (string, error) { return env.vmk.QueryEval(ctx, "gno.land/r/lz/st", "Sum()") })
		advTx(env, &out, "funcs", func(ctx sdk.Context) (string, error) {
			fs, err := env.vmk.QueryFuncs(ctx, "gno.land/r/lz/st")
			return fmt.Sprint(fs), err
		})
		return out
	}
	eager, lazy := run(false), run(true)
	for i := range eager {
		if eager[i] != lazy[i] {
			t.Errorf("\n eager: %s\n lazy:  %s", eager[i], lazy[i])
		}
	}
}

// A query pinned below a package's deploy height answers as eager does.
func TestLazyBlockNodesHistoricalQueryBeforeDeploy(t *testing.T) {
	run := func(lazy bool) string {
		env, addr := advSetup(t)
		cms := env.ctx.MultiStore().(store.CommitMultiStore)
		cms.SetStoreOptions(storetypes.StoreOptions{PruningOptions: storetypes.NewPruningOptions(100, 0)})
		h0 := cms.Commit().Version
		lazyDeploy(t, env, addr, advPkgs)
		cms.Commit()
		advRestart(env, lazy)
		hist, release, err := cms.MultiImmutableCacheWrapWithVersion(h0)
		require.NoError(t, err)
		defer release()
		var out string
		func() {
			defer func() {
				if r := recover(); r != nil {
					out = fmt.Sprintf("PANIC: %v", r)
				}
			}()
			res, err := env.vmk.QueryEval(env.ctx.WithMultiStore(hist), "gno.land/r/lz/st", "Names()")
			out = fmt.Sprintf("res=%q err=%v", res, err)
		}()
		return out
	}
	eager, lazy := run(false), run(true)
	t.Logf("\n eager: %s\n lazy:  %s", eager, lazy)
	require.Equal(t, eager, lazy)
}
