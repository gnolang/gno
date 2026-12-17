package sdk

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	bft "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store"
)

// spinDeadline charges a deadline meter built from ctx, the way the VM keeper
// builds a query's, until it panics.
func spinDeadline(ctx Context) {
	meter := store.NewDeadlineGasMeter(1<<60, QueryDeadline(ctx))
	for {
		meter.ConsumeGas(1, "spin")
	}
}

// TestBaseAppQueryTimeout checks that a custom-route query stopped by the
// deadline answers QueryTimeoutError, whether its handler panics or returns
// the error, and that the mapping goes by type: an error that only reads like
// a timeout, or that came after the deadline for another reason, keeps its own.
func TestBaseAppQueryTimeout(t *testing.T) {
	t.Parallel()

	mimic := store.DeadlineExceededError{Descriptor: "spin"}.Error()
	routerOpt := func(bapp *BaseApp) {
		bapp.Router().AddRoute("q", testHandler{query: func(ctx Context, req abci.RequestQuery) (res abci.ResponseQuery) {
			switch req.Path {
			case "q/panic":
				spinDeadline(ctx)
			case "q/error":
				// The keeper's way: recover the meter's panic into an error.
				defer func() {
					err := fmt.Errorf("wrapped: %w", recover().(error))
					res = ABCIResponseQueryFromError(err)
				}()
				spinDeadline(ctx)
			case "q/late":
				for !QueryDeadline(ctx).Load() {
					time.Sleep(time.Millisecond)
				}
				return ABCIResponseQueryFromError(std.ErrUnknownRequest("too large"))
			case "q/mimic-error":
				return ABCIResponseQueryFromError(errors.New(mimic))
			case "q/mimic-panic":
				panic(mimic)
			}
			return
		}})
	}
	app := setupBaseApp(t, routerOpt)
	app.SetQueryTimeout(5 * time.Millisecond)
	app.InitChain(abci.RequestInitChain{ChainID: "test-chain"})
	app.Commit()

	for _, path := range []string{"q/panic", "q/error"} {
		res := app.Query(abci.RequestQuery{Path: path})
		require.IsType(t, std.QueryTimeoutError{}, res.Error, "%s: %s", path, res.Log)
	}
	for path, want := range map[string]abci.Error{
		"q/late":        std.UnknownRequestError{},
		"q/mimic-error": abci.StringError(""),
		"q/mimic-panic": std.InternalError{},
	} {
		res := app.Query(abci.RequestQuery{Path: path})
		require.IsType(t, want, res.Error, "%s: %s", path, res.Log)
	}
}

func TestBaseAppQueryDeadlineScope(t *testing.T) {
	t.Parallel()

	const timeout = 5 * time.Millisecond
	const gas = 1000
	// Where the handlers ran, and whether the flag was there.
	var seen []string
	record := func(where string, ctx Context) {
		seen = append(seen, fmt.Sprintf("%s:%v", where, QueryDeadline(ctx) != nil))
	}
	anteOpt := func(bapp *BaseApp) {
		bapp.SetAnteHandler(func(ctx Context, tx Tx, simulate bool) (Context, Result, bool) {
			record(fmt.Sprintf("ante/%d", ctx.Mode()), ctx)
			return ctx.WithGasMeter(store.NewGasMeter(1 << 30)), Result{}, false
		})
	}
	routerOpt := func(bapp *BaseApp) {
		bapp.Router().AddRoute(routeMsgCounter, testHandler{
			process: func(ctx Context, msg Msg) Result {
				record(fmt.Sprintf("msg/%d", ctx.Mode()), ctx)
				// Outlive the timeout, then charge the replacement tx meter.
				time.Sleep(4 * timeout)
				ctx.GasMeter().ConsumeGas(gas, "work")
				return Result{}
			},
			query: func(ctx Context, req abci.RequestQuery) abci.ResponseQuery {
				record("query", ctx)
				return abci.ResponseQuery{}
			},
		})
	}
	app := setupBaseApp(t, anteOpt, routerOpt)
	app.SetQueryTimeout(timeout)
	app.InitChain(abci.RequestInitChain{ChainID: "test-chain"})
	app.Commit()

	txBytes, err := amino.Marshal(newTxCounter(0, 0))
	require.NoError(t, err)

	simRes := app.Simulate(txBytes)
	require.IsType(t, std.QueryTimeoutError{}, simRes.Error, simRes.Log)
	require.EqualValues(t, gas, simRes.GasUsed)

	res := app.Query(abci.RequestQuery{Path: ".app/simulate", Data: txBytes})
	require.IsType(t, std.QueryTimeoutError{}, res.Error, res.Log)
	require.Empty(t, res.Value)
	var wire abci.ResponseQuery
	require.NoError(t, amino.Unmarshal(amino.MustMarshal(res), &wire))
	require.IsType(t, std.QueryTimeoutError{}, wire.Error)

	require.True(t, app.CheckTx(abci.RequestCheckTx{Tx: txBytes}).IsOK())
	app.BeginBlock(abci.RequestBeginBlock{Header: &bft.Header{ChainID: "test-chain", Height: 2}})
	dres := app.DeliverTx(abci.RequestDeliverTx{Tx: txBytes})
	require.True(t, dres.IsOK(), dres.Log)

	require.True(t, app.Query(abci.RequestQuery{Path: routeMsgCounter + "/x"}).IsOK())
	app.SetQueryTimeout(0)
	require.True(t, app.Query(abci.RequestQuery{Path: routeMsgCounter + "/x"}).IsOK())

	sim, check, deliver := RunTxModeSimulate, RunTxModeCheck, RunTxModeDeliver
	require.Equal(t, []string{
		fmt.Sprintf("ante/%d:true", sim), fmt.Sprintf("msg/%d:true", sim),
		fmt.Sprintf("ante/%d:true", sim), fmt.Sprintf("msg/%d:true", sim),
		fmt.Sprintf("ante/%d:false", check),
		fmt.Sprintf("ante/%d:false", deliver), fmt.Sprintf("msg/%d:false", deliver),
		"query:true", "query:false",
	}, seen)
}

func TestSimulateAnteTimeoutGas(t *testing.T) {
	for _, abort := range []bool{false, true} {
		t.Run(fmt.Sprintf("abort=%t", abort), func(t *testing.T) {
			app := setupBaseApp(t, func(app *BaseApp) {
				app.SetAnteHandler(func(ctx Context, tx Tx, simulate bool) (Context, Result, bool) {
					ctx = ctx.WithGasMeter(store.NewGasMeter(tx.Fee.GasWanted))
					if abort {
						ctx.GasMeter().ConsumeGas(1000, "ante")
						res := ABCIResultFromError(std.ErrQueryTimeout("ante"))
						res.GasWanted = tx.Fee.GasWanted
						res.GasUsed = ctx.GasMeter().GasConsumed()
						return ctx, res, true
					}
					QueryDeadline(ctx).Store(true)
					ctx.GasMeter().ConsumeGas(1000, "ante")
					panic("deadline did not fire")
				})
			})
			app.SetQueryTimeout(time.Hour)
			app.InitChain(abci.RequestInitChain{ChainID: "test-chain"})
			app.Commit()
			tx := newTxCounter(0, 0)
			tx.Fee.GasWanted = 10000
			res := app.Simulate(amino.MustMarshal(tx))
			require.IsType(t, std.QueryTimeoutError{}, res.Error, res.Log)
			require.Equal(t, tx.Fee.GasWanted, res.GasWanted)
			require.EqualValues(t, 1000, res.GasUsed)
		})
	}
}
