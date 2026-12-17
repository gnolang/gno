package core

import (
	"fmt"
	"log/slog"
	"net/http"

	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/bft/rpc/config"
	ctypes "github.com/gnolang/gno/tm2/pkg/bft/rpc/core/types"
	rpc "github.com/gnolang/gno/tm2/pkg/bft/rpc/lib/server"
	rpctypes "github.com/gnolang/gno/tm2/pkg/bft/rpc/lib/types"
	"github.com/gnolang/gno/tm2/pkg/telemetry/traces"
)

// codeExecutionRefusedError is the error ABCIQuery returns for a query that
// runs code on a node whose rpc.allow_code_execution is false.
func codeExecutionRefusedError(path string) error {
	return rpctypes.NewHTTPStatusError(http.StatusForbidden, fmt.Sprintf(
		"query %q runs code, which this node does not allow over RPC (rpc.allow_code_execution = false)", path))
}

// ABCIQuery queries the application for some information.
func (env *Environment) ABCIQuery(ctx *rpctypes.Context, path string, data []byte, height int64, prove bool) (*ctypes.ResultABCIQuery, error) {
	_, span := traces.Tracer().Start(ctx.Context(), "ABCIQuery")
	defer span.End()
	// A query pays no fee, so code it runs costs only this node.
	// A refused query never reaches the app, so the setting cannot change a block.
	if !env.Config.AllowCodeExecution && env.QueryRunsCode != nil && env.QueryRunsCode(path) {
		return nil, codeExecutionRefusedError(path)
	}
	if !env.Config.AllowEvalQueries && env.EvalQuerier != nil && env.EvalQuerier.QueryIsEval(path) {
		return nil, rpctypes.NewHTTPStatusError(http.StatusForbidden, "expression queries disabled (rpc.allow_eval_queries = false)")
	}
	policy := env.Config.SimulatePolicy
	if filter := env.SimulateFilter; policy != "" && policy != config.SimulateAll && filter != nil && filter.QueryIsSimulate(path) {
		if policy != config.SimulateNoCode || !filter.CanSimulateWithoutCode(data) {
			return nil, rpctypes.NewHTTPStatusError(http.StatusForbidden, "simulation refused by rpc.simulate_policy = "+policy)
		}
	}
	resQuery, err := env.ProxyAppQuery.QuerySync(abci.RequestQuery{
		Path:   path,
		Data:   data,
		Height: height,
		Prove:  prove,
	})
	if err != nil {
		return nil, err
	}
	if env.Logger.Enabled(ctx.Context(), slog.LevelDebug) { // the clips allocate
		attrs := []any{
			"path", rpc.ClipForLog(path), "data", rpc.ClipForLog(data), "height", height,
			"response_height", resQuery.Height,
			"response_data_bytes", len(resQuery.Data), "value_bytes", len(resQuery.Value),
			"log", rpc.ClipForLog(resQuery.Log),
		}
		if resQuery.Error != nil {
			attrs = append(attrs, "error", rpc.ClipForLog(resQuery.Error.Error()))
		}
		env.Logger.Debug("ABCIQuery", attrs...)
	}
	return &ctypes.ResultABCIQuery{Response: resQuery}, nil
}

// ABCIInfo gets some info about the application.
func (env *Environment) ABCIInfo(ctx *rpctypes.Context) (*ctypes.ResultABCIInfo, error) {
	_, span := traces.Tracer().Start(ctx.Context(), "ABCIInfo")
	defer span.End()
	resInfo, err := env.ProxyAppQuery.InfoSync(abci.RequestInfo{})
	if err != nil {
		return nil, err
	}
	return &ctypes.ResultABCIInfo{Response: resInfo}, nil
}
