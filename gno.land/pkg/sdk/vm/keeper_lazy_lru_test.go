package vm

import (
	"fmt"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/store"
	"github.com/stretchr/testify/require"
)

// lruRun deploys, restarts with the given budget, then runs ops; between
// blocks it commits and trims, as the app's BeginBlocker does.
func lruRun(t *testing.T, lazy bool, budget int, midBlockTrim bool) ([]string, string, int) {
	t.Helper()
	const pp = "gno.land/r/lz/pp"
	env, addr := advSetup(t)
	lazyDeploy(t, env, addr, advPkgs)
	lazyDeploy(t, env, addr, lazyPkgs)
	var out []string
	advTx(env, &out, "deploy pp", func(ctx sdk.Context) (string, error) {
		return "", env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, pp, advPriv(pp, "pp", lazyPPV1)))
	})
	env.vmk.MaxCachedPackages = budget
	advRestart(env, lazy)
	out = nil
	cms := env.ctx.MultiStore().(store.CommitMultiStore)
	evicted := 0
	block := func() {
		cms.Commit()
		evicted += env.vmk.TrimBlockNodes()
	}
	call := func(pkg, fn string, args ...string) func(sdk.Context) (string, error) {
		return func(ctx sdk.Context) (string, error) {
			return env.vmk.Call(ctx, NewMsgCall(addr, nil, pkg, fn, args))
		}
	}
	eval := func(pkg, expr string) func(sdk.Context) (string, error) {
		return func(ctx sdk.Context) (string, error) { return env.vmk.QueryEval(ctx, pkg, expr) }
	}
	for i := range 3 {
		n := fmt.Sprint(i + 2)
		advTx(env, &out, "use", call("gno.land/r/lz/user", "Use", n))
		block()
		advTx(env, &out, "b.Do", call("gno.land/r/lz/bb", "Do", n))
		advTx(env, &out, "pp.Get", call(pp, "Get"))
		block()
		advTx(env, &out, "st.Sum", eval("gno.land/r/lz/st", "Sum()"))
		advTx(env, &out, "a.Total", eval("gno.land/r/lz/aa", "Total()"))
		block()
	}
	advTx(env, &out, "redeploy pp", func(ctx sdk.Context) (string, error) {
		return "", env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, pp, advPriv(pp, "pp", lazyPPV2)))
	})
	advTx(env, &out, "use", call("gno.land/r/lz/user", "Use", "9")) // pp now coldest
	if midBlockTrim {
		evicted += env.vmk.TrimBlockNodes() // wrong: v2 is not committed yet
	} else {
		block()
	}
	advTx(env, &out, "pp.Get v2", call(pp, "Get"))
	advTx(env, &out, "st.Fail", call("gno.land/r/lz/st", "Fail", "3"))
	block()
	advTx(env, &out, "pp.Peek", eval(pp, "Peek()"))
	return out, lazyStateHash(env), evicted
}

// With a budget of one package, lazy nodes are dropped and rebuilt between
// almost every block; gas, results and state must still match eager.
func TestLazyBlockNodesLRUMatchEager(t *testing.T) {
	eager, eh, _ := lruRun(t, false, 1, false)
	for _, budget := range []int{1, 2, 4} {
		lazy, lh, evicted := lruRun(t, true, budget, false)
		t.Logf("budget=%d evicted=%d", budget, evicted)
		require.Positive(t, evicted, "positive control: trim must evict")
		for i := range eager {
			if eager[i] != lazy[i] {
				t.Errorf("budget=%d\n eager: %s\n lazy:  %s", budget, eager[i], lazy[i])
			}
		}
		require.Equal(t, eh, lh, "budget=%d state", budget)
	}
}

// Why trim waits for the block boundary: mid-block, a package redeployed in
// this block rebuilds from its last committed (older) source.
func TestLazyBlockNodesLRUMidBlockTrimDiverges(t *testing.T) {
	eager, _, _ := lruRun(t, false, 1, true)
	lazy, _, _ := lruRun(t, true, 1, true)
	require.NotEqual(t, eager, lazy)
}
