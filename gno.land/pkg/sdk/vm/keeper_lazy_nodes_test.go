package vm

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"testing"

	"github.com/gnolang/gno/gno.land/pkg/gnoland/ugnot"
	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store"
	"github.com/stretchr/testify/require"
)

func lazyPkg(path, name, src string) []*std.MemFile {
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(path)},
		{Name: "src.gno", Body: "package " + name + "\n\n" + src},
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files
}

var lazyPkgs = []struct{ path, name, src string }{
	{"gno.land/p/lz/lib", "lib", `
type Pt struct{ X, Y int }
func (p Pt) Sum() int { return p.X + p.Y }
type Adder interface{ Sum() int }
const K = 7
func Make(n int) []Adder { out := []Adder{}; for i := 0; i < n; i++ { out = append(out, Pt{i, K}) }; return out }
`},
	{"gno.land/r/lz/aa", "aa", `
import "gno.land/p/lz/lib"
var pts []lib.Adder
var total int
func Add(cur realm, n int) int { pts = append(pts, lib.Make(n)...); for _, p := range pts { total += p.Sum() }; return total }
func Total() int { return total }
`},
	{"gno.land/r/lz/bb", "bb", `
import ("gno.land/p/lz/lib"; "gno.land/r/lz/aa")
var last lib.Pt
func Do(cur realm, n int) int { last = lib.Pt{n, aa.Add(cross(cur), n)}; return last.Sum() }
`},
}

// ops runs the same transactions on env and returns gas and results per op.
func lazyOps(t *testing.T, env testEnv) []string {
	t.Helper()
	addr := crypto.AddressFromPreimage([]byte("lazy"))
	var out []string
	tx := func(label string, f func(ctx sdk.Context) (string, error)) {
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(store.NewGasMeter(DefaultQueryMaxGas)))
		res, err := f(ctx)
		if err == nil {
			env.vmk.CommitGnoTransactionStore(ctx)
		}
		out = append(out, fmt.Sprintf("%s gas=%d res=%q err=%v", label, ctx.GasMeter().GasConsumed(), res, err))
	}
	call := func(pkg, fn string, args ...string) func(sdk.Context) (string, error) {
		return func(ctx sdk.Context) (string, error) {
			return env.vmk.Call(ctx, NewMsgCall(addr, nil, pkg, fn, args))
		}
	}
	tx("call b.Do", call("gno.land/r/lz/bb", "Do", "3"))
	tx("call a.Add", call("gno.land/r/lz/aa", "Add", "2"))
	tx("eval a", func(ctx sdk.Context) (string, error) { return env.vmk.QueryEval(ctx, "gno.land/r/lz/aa", "Total()") })
	tx("add c", func(ctx sdk.Context) (string, error) {
		const path = "gno.land/r/lz/cc"
		return "", env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, path, lazyPkg(path, "cc", `
import ("gno.land/p/lz/lib"; "gno.land/r/lz/bb")
func Go(cur realm) int { return bb.Do(cross(cur), lib.K) }
`)))
	})
	tx("call c.Go", call("gno.land/r/lz/cc", "Go"))
	tx("run", func(ctx sdk.Context) (string, error) {
		return env.vmk.Run(ctx, NewMsgRun(addr, nil, lazyPkg("gno.land/e/"+addr.String()+"/run", "main", `
import "gno.land/p/lz/lib"
func main() { println(lib.Pt{1, 2}.Sum()) }
`)))
	})
	return out
}

func lazyStateHash(env testEnv) string {
	h := sha256.New()
	for _, key := range []store.StoreKey{env.vmk.baseKey, env.vmk.iavlKey} {
		it := env.ctx.MultiStore().GetStore(key).Iterator(nil, nil, nil)
		for ; it.Valid(); it.Next() {
			h.Write(it.Key())
			h.Write(it.Value())
		}
		it.Close()
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// A node that rebuilds block nodes lazily must compute exactly what a node
// that rebuilt them all at start computes: same gas, results and state.
func TestLazyBlockNodesMatchEager(t *testing.T) {
	run := func(lazy bool) ([]string, string) {
		env := setupTestEnv()
		addr := crypto.AddressFromPreimage([]byte("lazy"))
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(store.NewGasMeter(DefaultQueryMaxGas)))
		env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, addr))
		env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(100_000_000_000)))
		env.vmk.CommitGnoTransactionStore(ctx)
		for _, p := range lazyPkgs {
			ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(store.NewGasMeter(DefaultQueryMaxGas)))
			require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, p.path, lazyPkg(p.path, p.name, p.src))))
			env.vmk.CommitGnoTransactionStore(ctx)
		}
		// restart
		env.vmk.gnoStore = nil
		env.vmk.LazyBlockNodes = lazy
		ms := env.ctx.MultiStore().MultiCacheWrap()
		env.vmk.Initialize(log.NewNoopLogger(), ms)
		ms.MultiWrite()
		env.vmk.PopulateStdlibCache()
		return lazyOps(t, env), lazyStateHash(env)
	}
	eager, eagerHash := run(false)
	lazy, lazyHash := run(true)
	for _, line := range eager {
		t.Log(line)
	}
	require.Equal(t, eager, lazy)
	require.Equal(t, eagerHash, lazyHash)
}
