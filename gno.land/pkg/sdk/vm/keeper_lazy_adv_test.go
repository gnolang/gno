package vm

import (
	"fmt"
	"testing"

	"github.com/gnolang/gno/gno.land/pkg/gnoland/ugnot"
	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

func advPriv(path, name, src string) []*std.MemFile {
	return []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(path) + "\nprivate = true"},
		{Name: "src.gno", Body: "package " + name + "\n\n" + src},
	}
}

func advTx(env testEnv, out *[]string, label string, f func(ctx sdk.Context) (string, error)) {
	advTxGas(env, DefaultQueryMaxGas, out, label, f)
}

// advTxGas runs f as baseapp.runTx does: on a per-tx cache of the block
// state, written back only on success.
func advTxGas(env testEnv, gas int64, out *[]string, label string, f func(ctx sdk.Context) (string, error)) {
	msc := env.ctx.MultiStore().MultiCacheWrap()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithMultiStore(msc).WithGasMeter(store.NewGasMeter(gas)))
	var res string
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("PANIC: %v", r)
			}
		}()
		res, err = f(ctx)
	}()
	if err == nil {
		env.vmk.CommitGnoTransactionStore(ctx)
		msc.MultiWrite()
	}
	*out = append(*out, fmt.Sprintf("%s gas=%d res=%q err=%v", label, ctx.GasMeter().GasConsumed(), res, err))
}

func advSetup(t *testing.T) (testEnv, crypto.Address) {
	env := setupTestEnv()
	addr := crypto.AddressFromPreimage([]byte("lazy"))
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(store.NewGasMeter(DefaultQueryMaxGas)))
	env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, addr))
	env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(100_000_000_000)))
	env.vmk.CommitGnoTransactionStore(ctx)
	return env, addr
}

// advRestart commits, as a node does before it stops, then restarts the keeper.
func advRestart(env testEnv, lazy bool) {
	cms := env.ctx.MultiStore().(store.CommitMultiStore)
	cms.Commit()
	env.vmk.LazySource = func() (store.MultiStore, func(), error) {
		return cms.MultiImmutableCacheWrapWithVersion(cms.LastCommitID().Version)
	}
	env.vmk.gnoStore = nil
	env.vmk.LazyBlockNodes = lazy
	ms := env.ctx.MultiStore().MultiCacheWrap()
	env.vmk.Initialize(log.NewNoopLogger(), ms)
	ms.MultiWrite()
	env.vmk.PopulateStdlibCache()
}

// A query pinned to an old height sees the old source of a redeployed private
// realm; its rebuild of that old source must stay private to the query.
func TestLazyBlockNodesHistoricalQuery(t *testing.T) {
	const path = "gno.land/r/lz/pp"
	run := func(lazy, histQuery bool) []string {
		env, addr := advSetup(t)
		cms := env.ctx.MultiStore().(store.CommitMultiStore)
		cms.SetStoreOptions(storetypes.StoreOptions{PruningOptions: storetypes.NewPruningOptions(100, 0)})
		var out []string
		advTx(env, &out, "deploy v1", func(ctx sdk.Context) (string, error) {
			return "", env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, path, advPriv(path, "pp", `
var n int
func Get(cur realm) int { n++; return 1000 + n }
func Peek() int { return 1000 + n }
`)))
		})
		v1 := cms.Commit().Version
		advTx(env, &out, "deploy v2", func(ctx sdk.Context) (string, error) {
			return "", env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, path, advPriv(path, "pp", `
var n int
var m int
func helper() int { m += 2; return m }
func Get(cur realm) int { n++; return 2000 + n + helper() }
func Peek() int { return 2000 + n + m }
`)))
		})
		cms.Commit()
		advRestart(env, lazy)
		out = nil
		if histQuery {
			hist, release, err := cms.MultiImmutableCacheWrapWithVersion(v1)
			require.NoError(t, err)
			qctx := env.ctx.WithMultiStore(hist)
			func() {
				defer func() { recover() }()
				res, err := env.vmk.QueryEval(qctx, path, "Peek()")
				out = append(out, fmt.Sprintf("hist query res=%q err=%v", res, err))
			}()
			release()
		}
		advTx(env, &out, "call Get", func(ctx sdk.Context) (string, error) {
			return env.vmk.Call(ctx, NewMsgCall(addr, nil, path, "Get", nil))
		})
		advTx(env, &out, "eval Peek", func(ctx sdk.Context) (string, error) {
			return env.vmk.QueryEval(ctx, path, "Peek()")
		})
		return out
	}
	for _, hq := range []bool{false, true} {
		eager := run(false, hq)
		lazy := run(true, hq)
		t.Logf("histQuery=%v\n eager=%v\n lazy =%v", hq, eager, lazy)
		require.Equal(t, eager, lazy, "histQuery=%v", hq)
	}
}

var advPkgs = []struct{ path, name, src string }{
	{"gno.land/p/lz/base", "base", `
import "strconv"
type ID int
func (i ID) String() string { return "id" + strconv.Itoa(int(i)) }
type Named interface{ String() string }
type Node struct { Id ID; Next *Node; F func(int) int }
type Alias = Node
const Big = 1 << 40
var Reg = map[string]int{"a": 1}
func Mk(i int) *Node { k := i * 2; return &Node{Id: ID(i), F: func(x int) int { return x + k }} }
`},
	{"gno.land/p/lz/mid", "mid", `
import ("gno.land/p/lz/base"; "strings")
type Wrap struct { base.Node; Tags []string }
func (w *Wrap) Join() string { return strings.Join(w.Tags, ",") + w.Id.String() }
type List []base.Named
func New(i int) *Wrap { n := base.Mk(i); return &Wrap{Node: *n, Tags: []string{"t", n.Id.String()}} }
var Shared base.Alias
`},
	{"gno.land/r/lz/st", "st", `
import ("gno.land/p/lz/base"; "gno.land/p/lz/mid")
var all []*mid.Wrap
var names mid.List
var fn func(int) int
var head *base.Node
func Push(cur realm, i int) string {
	w := mid.New(i); all = append(all, w); names = append(names, w.Id)
	fn = w.F; head = &base.Node{Id: base.ID(i), Next: head, F: fn}
	return w.Join()
}
func Fail(cur realm, i int) string { w := mid.New(i); all = append(all, w); panic("boom " + w.Join()) }
func Sum() int { s := 0; for _, w := range all { s += w.F(int(w.Id)) }; if fn != nil { s += fn(1) }; for n := head; n != nil; n = n.Next { s += n.F(1) }; return s }
func Names() string { o := ""; for _, n := range names { o += n.String() }; return o }
`},
	{"gno.land/r/lz/user", "user", `
import ("gno.land/r/lz/st"; "gno.land/p/lz/base")
var last base.Named
func Use(cur realm, i int) string { s := st.Push(cross(cur), i); last = base.ID(i + int(base.Big>>40)); return s + last.String() }
`},
}

func TestLazyBlockNodesSequences(t *testing.T) {
	type op struct {
		label string
		f     func(env testEnv, addr crypto.Address) func(sdk.Context) (string, error)
	}
	call := func(pkg, fn string, args ...string) func(testEnv, crypto.Address) func(sdk.Context) (string, error) {
		return func(env testEnv, addr crypto.Address) func(sdk.Context) (string, error) {
			return func(ctx sdk.Context) (string, error) {
				return env.vmk.Call(ctx, NewMsgCall(addr, nil, pkg, fn, args))
			}
		}
	}
	eval := func(pkg, expr string) func(testEnv, crypto.Address) func(sdk.Context) (string, error) {
		return func(env testEnv, addr crypto.Address) func(sdk.Context) (string, error) {
			return func(ctx sdk.Context) (string, error) { return env.vmk.QueryEval(ctx, pkg, expr) }
		}
	}
	runMsg := func(body string) func(testEnv, crypto.Address) func(sdk.Context) (string, error) {
		return func(env testEnv, addr crypto.Address) func(sdk.Context) (string, error) {
			return func(ctx sdk.Context) (string, error) {
				return env.vmk.Run(ctx, NewMsgRun(addr, nil, lazyPkg("gno.land/e/"+addr.String()+"/run", "main", body)))
			}
		}
	}
	addPkg := func(path, name, src string) func(testEnv, crypto.Address) func(sdk.Context) (string, error) {
		return func(env testEnv, addr crypto.Address) func(sdk.Context) (string, error) {
			return func(ctx sdk.Context) (string, error) {
				return "", env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, path, lazyPkg(path, name, src)))
			}
		}
	}
	ops := map[string]op{
		"fail":   {"fail", call("gno.land/r/lz/st", "Fail", "3")},
		"push":   {"push", call("gno.land/r/lz/st", "Push", "4")},
		"use":    {"use", call("gno.land/r/lz/user", "Use", "5")},
		"sum":    {"sum", eval("gno.land/r/lz/st", "Sum()")},
		"names":  {"names", eval("gno.land/r/lz/st", "Names()")},
		"nopkg":  {"nopkg", call("gno.land/r/lz/nope", "X")},
		"evalno": {"evalno", eval("gno.land/r/lz/nope", "X()")},
		"run": {"run", runMsg(`
import ("gno.land/p/lz/mid"; "gno.land/r/lz/st"; "gno.land/p/lz/base")
func main() { w := mid.New(9); var n base.Named = w.Id; println(w.Join(), n.String(), st.Sum(), st.Names(), base.Reg["a"]) }
`)},
		"runbad": {"runbad", runMsg(`
import "gno.land/p/lz/mid"
func main() { var x int = mid.New(1) }
`)},
		"add": {"add", addPkg("gno.land/r/lz/late", "late", `
import ("gno.land/p/lz/mid"; "gno.land/p/lz/base")
type T struct{ mid.Wrap }
var v = T{*mid.New(7)}
var n base.Named = v.Id
func Get(cur realm) string { return v.Join() + n.String() }
`)},
		"late": {"late", call("gno.land/r/lz/late", "Get")},
		"addbad": {"addbad", addPkg("gno.land/r/lz/bad", "bad", `
import "gno.land/p/lz/mid"
var v = mid.New(7)
func init() { panic("no " + v.Join()) }
`)},
	}
	seqs := [][]string{
		{"fail", "push", "use", "sum", "names", "run", "add", "late"},
		{"sum", "names", "push", "sum", "use", "late", "add", "late", "run"},
		{"run", "use", "fail", "sum"},
		{"runbad", "addbad", "add", "late", "push", "names"},
		{"nopkg", "evalno", "add", "fail", "use", "run", "sum"},
		{"names", "run", "push"},
	}
	run := func(lazy bool, seq []string) ([]string, string) {
		env, addr := advSetup(t)
		for _, p := range advPkgs {
			ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(store.NewGasMeter(DefaultQueryMaxGas)))
			require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, p.path, lazyPkg(p.path, p.name, p.src))))
			env.vmk.CommitGnoTransactionStore(ctx)
		}
		var pre []string
		advTx(env, &pre, "pre", ops["push"].f(env, addr))
		advTx(env, &pre, "pre", ops["use"].f(env, addr))
		advRestart(env, lazy)
		var out []string
		for _, name := range seq {
			advTx(env, &out, name, ops[name].f(env, addr))
		}
		return out, lazyStateHash(env)
	}
	for i, seq := range seqs {
		eager, eh := run(false, seq)
		lazy, lh := run(true, seq)
		for j := range eager {
			if j < len(lazy) && eager[j] != lazy[j] {
				t.Errorf("seq %d op %d\n eager: %s\n lazy:  %s", i, j, eager[j], lazy[j])
			}
		}
		if eh != lh {
			t.Errorf("seq %d: state hash differs", i)
		}
		if i == 0 {
			for _, l := range eager {
				t.Log(l)
			}
		}
	}
}

// A query at the latest height rebuilds a private realm while a deliver tx
// redeploys it; the query's rebuild must never reach the shared map.
func TestLazyBlockNodesQueryVsRedeployRace(t *testing.T) {
	const path = "gno.land/r/lz/pp"
	v1 := `
var n int
func Get(cur realm) int { n++; return 1000 + n }
func Peek() int { return 1000 + n }
`
	v2 := `
var n int
var m int
func helper() int { m += 2; return m }
func Get(cur realm) int { n++; return 2000 + n + helper() }
func Peek() int { return 2000 + n + m }
`
	run := func(lazy bool) []string {
		env, addr := advSetup(t)
		cms := env.ctx.MultiStore().(store.CommitMultiStore)
		cms.SetStoreOptions(storetypes.StoreOptions{PruningOptions: storetypes.NewPruningOptions(100, 0)})
		var out []string
		advTx(env, &out, "deploy v1", func(ctx sdk.Context) (string, error) {
			return "", env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, path, advPriv(path, "pp", v1)))
		})
		latest := cms.Commit().Version
		advRestart(env, lazy)
		out = nil
		redeploy := func() {
			advTx(env, &out, "redeploy v2", func(ctx sdk.Context) (string, error) {
				return "", env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, path, advPriv(path, "pp", v2)))
			})
		}
		view, release, err := cms.MultiImmutableCacheWrapWithVersion(latest)
		require.NoError(t, err)
		defer release()
		query := func() {
			defer func() { recover() }()
			res, err := env.vmk.QueryEval(env.ctx.WithMultiStore(view), path, "Peek()")
			t.Logf("lazy=%v query: res=%q err=%v", lazy, res, err)
		}
		qdone := make(chan struct{})
		go func() { defer close(qdone); query() }()
		redeploy()
		<-qdone
		advTx(env, &out, "call Get", func(ctx sdk.Context) (string, error) {
			return env.vmk.Call(ctx, NewMsgCall(addr, nil, path, "Get", nil))
		})
		return out
	}
	eager := run(false)
	lazy := run(true)
	t.Logf("\n eager=%v\n lazy =%v", eager, lazy)
	require.Equal(t, eager, lazy)
}

func TestLazyBlockNodesConcurrentQueries(t *testing.T) {
	env, addr := advSetup(t)
	for _, p := range advPkgs {
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(store.NewGasMeter(DefaultQueryMaxGas)))
		require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, p.path, lazyPkg(p.path, p.name, p.src))))
		env.vmk.CommitGnoTransactionStore(ctx)
	}
	cms := env.ctx.MultiStore().(store.CommitMultiStore)
	cms.SetStoreOptions(storetypes.StoreOptions{PruningOptions: storetypes.NewPruningOptions(100, 0)})
	latest := cms.Commit().Version
	advRestart(env, true)
	done := make(chan struct{})
	for g := 0; g < 4; g++ {
		g := g
		go func() {
			defer func() { done <- struct{}{} }()
			for i := 0; i < 5; i++ {
				view, release, err := cms.MultiImmutableCacheWrapWithVersion(latest)
				if err != nil {
					t.Error(err)
					return
				}
				func() {
					defer func() {
						if r := recover(); r != nil {
							t.Errorf("query panic: %v", r)
						}
					}()
					expr := []string{"Sum()", "Names()"}[(g+i)%2]
					if _, err := env.vmk.QueryEval(env.ctx.WithMultiStore(view), "gno.land/r/lz/st", expr); err != nil {
						t.Errorf("query: %v", err)
					}
				}()
				release()
			}
		}()
	}
	var out []string
	for i := 0; i < 3; i++ {
		advTx(env, &out, "use", func(ctx sdk.Context) (string, error) {
			return env.vmk.Call(ctx, NewMsgCall(addr, nil, "gno.land/r/lz/user", "Use", []string{"5"}))
		})
	}
	for g := 0; g < 4; g++ {
		<-done
	}
	t.Log(out)
}

// A deliver tx's first lookup of a package races a query rebuilding it.
func TestLazyBlockNodesTxWaitsOnQueryRebuild(t *testing.T) {
	run := func(lazy bool) []string {
		env, addr := advSetup(t)
		for _, p := range advPkgs {
			ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(store.NewGasMeter(DefaultQueryMaxGas)))
			require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, p.path, lazyPkg(p.path, p.name, p.src))))
			env.vmk.CommitGnoTransactionStore(ctx)
		}
		advRestart(env, lazy)
		var out []string
		push := func() {
			advTx(env, &out, "push", func(ctx sdk.Context) (string, error) {
				return env.vmk.Call(ctx, NewMsgCall(addr, nil, "gno.land/r/lz/st", "Push", []string{"4"}))
			})
		}
		qdone := make(chan struct{})
		go func() {
			defer close(qdone)
			defer func() { recover() }()
			env.vmk.QueryEval(env.ctx, "gno.land/r/lz/st", "Names()")
		}()
		push()
		<-qdone
		push()
		return out
	}
	eager := run(false)
	lazy := run(true)
	t.Logf("\n eager=%v\n lazy =%v", eager, lazy)
	require.Equal(t, eager, lazy)
}
