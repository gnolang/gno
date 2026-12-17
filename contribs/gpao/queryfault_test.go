package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoclient"
	"github.com/gnolang/gno/gno.land/pkg/integration"
	vm "github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	"github.com/gnolang/gno/gnovm/pkg/gnoenv"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	rpcclient "github.com/gnolang/gno/tm2/pkg/bft/rpc/client"
	ctypes "github.com/gnolang/gno/tm2/pkg/bft/rpc/core/types"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// answeringClient is an RPC client whose every ABCI query is answered, with the
// given response, by a node that was reached.
type answeringClient struct {
	rpcclient.Client
	resp abci.ResponseQuery
}

func (c answeringClient) ABCIQuery(context.Context, string, []byte) (*ctypes.ResultABCIQuery, error) {
	return &ctypes.ResultABCIQuery{Response: c.resp}, nil
}

func TestSimulationTimeoutLeavesApprovalUndecided(t *testing.T) {
	rpc := answeringClient{resp: abci.ResponseQuery{
		ResponseBase: abci.ResponseBase{Error: std.QueryTimeoutError{}},
	}}
	client := gnoclient.Client{RPCClient: rpc}
	res, err := client.SimulateResult(&std.Tx{})
	require.ErrorIs(t, err, std.QueryTimeoutError{})
	require.Equal(t, verdictUnknown, classifySimulate(res, err))
}

// TestNodeAnswersAboutItselfAreNotAMiss pins the line between "nothing is
// stored at this path" and "the node could not answer". Both arrive as a
// query error from a node that was reached; only the first is evidence about
// the import.
func TestNodeAnswersAboutItselfAreNotAMiss(t *testing.T) {
	cases := map[string]struct {
		answer          abci.Error
		wantUnavailable bool
	}{
		"file is not available":            {vm.InvalidFileError{}, false},
		"file is not available, pointer":   {&vm.InvalidFileError{}, false},
		"package is not available":         {vm.InvalidPackageError{}, false},
		"internal error, state unloadable": {std.InternalError{}, true},
		"unknown request, route missing":   {std.UnknownRequestError{}, true},
		"string error":                     {abci.StringError("failed to load state at height 12"), true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			g := newRPCGetter(t.Context(), answeringClient{resp: abci.ResponseQuery{
				ResponseBase: abci.ResponseBase{Error: tc.answer},
			}})

			body, err := g.query("gno.land/p/nobody/nothing")
			require.Nil(t, body)
			require.Error(t, err)
			assert.Equal(t, tc.wantUnavailable, errors.Is(err, errResolverUnavailable),
				"a node saying something about itself is not evidence about the import; a node saying nothing is stored is")
			if tc.wantUnavailable {
				assert.ErrorIs(t, g.transportErr, errResolverUnavailable,
					"the fault must be remembered so a failed typecheck is outranked by it")
			} else {
				assert.NoError(t, g.transportErr,
					"a genuine miss records no fault, so the typecheck's verdict stands")
			}
		})
	}
}

// TestPackageStatusIsAnAnswerOrAFault pins how vm/qpkgmeta_json is read. An
// absent path is a successful "absent" (VMKeeper.QueryPackageMeta), so unlike
// vm/qfile the route has no error that is evidence about the path: every
// error is the node describing itself, and is remembered as a fault so the
// verification it interrupted is left pending rather than judged.
func TestPackageStatusIsAnAnswerOrAFault(t *testing.T) {
	cases := map[string]struct {
		resp       abci.ResponseQuery
		wantStatus string
	}{
		"answered inert": {
			resp: abci.ResponseQuery{ResponseBase: abci.ResponseBase{
				Data: []byte(`{"path":"gno.land/p/x/y","status":"inert","pending":true}`),
			}},
			wantStatus: vm.PackageStatusInert,
		},
		"answered absent": {
			resp: abci.ResponseQuery{ResponseBase: abci.ResponseBase{
				Data: []byte(`{"path":"gno.land/p/x/y","status":"absent"}`),
			}},
			wantStatus: vm.PackageStatusAbsent,
		},
		"unknown request, route missing": {
			resp: abci.ResponseQuery{ResponseBase: abci.ResponseBase{Error: std.UnknownRequestError{}}},
		},
		"internal error, state unloadable": {
			resp: abci.ResponseQuery{ResponseBase: abci.ResponseBase{Error: std.InternalError{}}},
		},
		"unreadable answer": {
			resp: abci.ResponseQuery{ResponseBase: abci.ResponseBase{Data: []byte("not json")}},
		},
		"an answer with no status": {
			resp: abci.ResponseQuery{ResponseBase: abci.ResponseBase{Data: []byte(`{}`)}},
		},
		"a null answer": {
			resp: abci.ResponseQuery{ResponseBase: abci.ResponseBase{Data: []byte(`null`)}},
		},
		"a status this build does not know": {
			resp: abci.ResponseQuery{ResponseBase: abci.ResponseBase{
				Data: []byte(`{"path":"gno.land/p/x/y","status":"quarantined"}`),
			}},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			g := newRPCGetter(t.Context(), answeringClient{resp: tc.resp})

			status, err := g.status("gno.land/p/x/y")
			if tc.wantStatus != "" {
				require.NoError(t, err)
				assert.Equal(t, tc.wantStatus, status)
				assert.NoError(t, g.transportErr, "an answer records no fault")
				return
			}
			require.ErrorIs(t, err, errResolverUnavailable,
				"the route never says anything about the path through an error, so an error is about the node")
			assert.ErrorIs(t, g.transportErr, errResolverUnavailable,
				"the fault must be remembered so prepare reports it instead of a classification it never got")
		})
	}
}

// TestGenuineMissFromARealNode pins the wire form of a miss, so the type
// switch above matches what a node actually sends rather than what the keeper
// constructs.
func TestGenuineMissFromARealNode(t *testing.T) {
	cfg := integration.TestingMinimalNodeConfig(gnoenv.RootDir())
	cfg.SkipGenesisSigVerification = true
	node, remote := integration.TestingInMemoryNode(t, log.NewNoopLogger(), cfg)
	defer node.Stop()

	rpc, err := rpcclient.NewHTTPClient(remote)
	require.NoError(t, err)
	g := newRPCGetter(t.Context(), rpc)

	const path = "gno.land/p/nobody/nothing"
	body, err := g.query(path)
	require.Nil(t, body)
	require.Error(t, err)
	assert.NotErrorIs(t, err, errResolverUnavailable,
		"a healthy node answering that nothing is stored at %q is a verdict, not a fault: %T", path, err)
	assert.NoError(t, g.transportErr)
	assert.Nil(t, g.GetMemPackage(path))
}

// stalledNode starts a node that accepts the connection and never answers, and
// returns its address. Its handlers are released before the server closes,
// since Close waits on them.
func stalledNode(t *testing.T) string {
	t.Helper()
	stall := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-stall:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(stall) })
	return srv.URL
}

// TestStalledRemoteIsNotABudgetOverrun: a node that accepts the connection and
// never answers must be reported as unavailable, not as a package that ran out
// of verification time -- whether the parent's import walk or the child is the
// one waiting on it.
func TestStalledRemoteIsNotABudgetOverrun(t *testing.T) {
	stalled := stalledNode(t)

	cases := map[string]func(t *testing.T) *oracle{
		"in the parent": func(t *testing.T) *oracle {
			t.Helper()
			return newTestOracleAt(t, stalled)
		},
		"in the child": func(t *testing.T) *oracle {
			t.Helper()
			// The parent's walk is refused at once and hands over nothing, so
			// the child is the one left waiting.
			o := newTestOracle(t)
			o.cfg.remote = stalled
			return o
		},
	}
	for name, newOracle := range cases {
		t.Run(name, func(t *testing.T) {
			o := newOracle(t)
			// The stall is ended by the prepare budget alone: neither side has
			// a per-request timeout shorter than it.
			o.cfg.prepareBudget = 3 * time.Second
			o.cfg.verifyBudget = 10 * time.Second

			err := o.verify(context.Background(), packageImportingChainOnly())
			require.ErrorIs(t, err, errVerifyUnavailable,
				"the network under the resolver stalled; that says nothing about the package")
			assert.NotErrorIs(t, err, errVerifyBudget,
				"a stall must not count against the package's budget allowance, which gives up after %d", maxOverBudgetAttempts)
		})
	}
}
