package gnoweb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb/feature/state"
	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/bft/rpc/client"
	ctypes "github.com/gnolang/gno/tm2/pkg/bft/rpc/core/types"
	rpcserver "github.com/gnolang/gno/tm2/pkg/bft/rpc/lib/server"
	rpctypes "github.com/gnolang/gno/tm2/pkg/bft/rpc/lib/types"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/stretchr/testify/require"
)

// TestClassifyQueryErrorTimeout checks that a query the node stopped at its
// wall-clock timeout answers 408, not a 500.
func TestClassifyQueryErrorTimeout(t *testing.T) {
	// As decoded from an RPC response, and as wrapped on the node.
	for _, qerr := range []error{std.QueryTimeoutError{}, std.ErrQueryTimeout("stopped")} {
		_, _, err := classifyQueryError(qerr)
		require.ErrorIs(t, err, ErrClientTimeout)
		status, _ := clientErrorMessage(err, 0)
		require.Equal(t, http.StatusRequestTimeout, status)
	}
}

// A node without an endpoint answers UnknownRequestError, which callers that
// can do without the query tell apart from a failing node.
func TestClassifyQueryErrorUnknownQuery(t *testing.T) {
	for _, qerr := range []error{std.UnknownRequestError{}, std.ErrUnknownRequest("unknown vm query endpoint qpkgmeta_json")} {
		_, level, err := classifyQueryError(qerr)
		require.ErrorIs(t, err, ErrClientUnknownQuery)
		require.Equal(t, slog.LevelDebug, level)
	}
}

// TestCheckResponseSizeRejectsOversized: checkResponseSize refuses query data
// longer than maxRPCResponseSize and accepts data up to it.
func TestCheckResponseSizeRejectsOversized(t *testing.T) {
	for _, tc := range []struct {
		name    string
		size    int
		wantErr error
	}{
		{"empty", 0, nil},
		{"under cap", 1024, nil},
		{"at cap", maxRPCResponseSize, nil},
		{"one byte over cap", maxRPCResponseSize + 1, ErrClientResponseTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkResponseSize(make([]byte, tc.size))
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want errors.Is(%v)", err, tc.wantErr)
			}
		})
	}
}

// clientAnswering returns a client whose node answers every query with
// listing as its data.
func clientAnswering(listing string) ClientAdapter {
	return NewRPCClientAdapter(newDiscardLogger(), client.NewRPCClient(&pathsCaller{listing: listing}), "gno.land", 0)
}

// TestRPCResponseSizeCap pins that a realm's Render output, which gnoweb does
// not decode with amino, returns vm.MaxQueryOutputBytes bytes and refuses one
// more, like every answer.
func TestRPCResponseSizeCap(t *testing.T) {
	t.Parallel()

	realmAnswering := func(size int) error {
		_, err := clientAnswering(strings.Repeat("x", size)).Realm(context.Background(), "/r/demo", "")
		return err
	}
	require.NoError(t, realmAnswering(vm.MaxQueryOutputBytes))
	require.ErrorIs(t, realmAnswering(vm.MaxQueryOutputBytes+1), ErrClientResponseTooLarge)
}

// TestClientErrorMessageTooLarge pins that a refused node answer shows as a
// 502, as the state explorer shows it, rather than an internal error.
func TestClientErrorMessageTooLarge(t *testing.T) {
	t.Parallel()

	err := fmt.Errorf("unable to query qdoc for /r/demo: %w", ErrClientResponseTooLarge)
	status, msg := clientErrorMessage(err, 0)
	require.Equal(t, http.StatusBadGateway, status)
	require.Equal(t, "upstream response too large", msg)
}

// TestAminoJSONQuerySizeCap pins that every query gnoweb amino-decodes whole
// returns an answer of exactly vm.MaxQueryOutputBytes and refuses one byte more.
func TestAminoJSONQuerySizeCap(t *testing.T) {
	t.Parallel()

	// A qdoc answer, padded with spaces that amino skips.
	const docJSON = `{"package_path":"gno.land/r/demo","package_line":"","package_doc":"","bugs":[],"values":[],"funcs":[],"types":[]}`
	docAnswering := func(size int) ClientAdapter {
		return clientAnswering(docJSON + strings.Repeat(" ", size-len(docJSON)))
	}
	queries := map[string]func(ClientAdapter) error{
		"Doc": func(c ClientAdapter) error {
			_, err := c.Doc(context.Background(), "/r/demo", 0)
			return err
		},
		"StatePkg": func(c ClientAdapter) error {
			_, err := c.StatePkg(context.Background(), "/r/demo", 0)
			return err
		},
		"StateObject": func(c ClientAdapter) error {
			_, err := c.StateObject(context.Background(), "ffffffffffffffffffffffffffffffffffffffff:1", 0)
			return err
		},
		"StateType": func(c ClientAdapter) error {
			_, err := c.StateType(context.Background(), "gno.land/r/demo.T", 0)
			return err
		},
	}
	for name, query := range queries {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, query(docAnswering(vm.MaxQueryOutputBytes)))
			require.ErrorIs(t, query(docAnswering(vm.MaxQueryOutputBytes+1)), ErrClientResponseTooLarge)
		})
	}
}

// The node client refuses a response once it passes maxRPCResponseBodySize,
// without waiting for the rest of it, and still takes maxRPCResponseSize of data.
func TestNodeClientResponseBodyCap(t *testing.T) {
	query := func(t *testing.T, handler http.HandlerFunc) ([]byte, error) {
		t.Helper()
		srv := httptest.NewServer(handler)
		t.Cleanup(srv.Close)
		cli, err := newNodeClient(srv.URL, 5*time.Second)
		require.NoError(t, err)
		adapter := NewRPCClientAdapter(slog.New(slog.DiscardHandler), cli, "gno.land", 0)
		return adapter.Realm(context.Background(), "/r/test", "")
	}

	t.Run("over the cap", func(t *testing.T) {
		_, err := query(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"x","result":{"response":{"ResponseBase":{"Data":"`))
			_, _ = w.Write(bytes.Repeat([]byte("A"), maxRPCResponseBodySize))
			w.(http.Flusher).Flush()
			<-r.Context().Done() // the body never ends
		})
		require.ErrorIs(t, err, ErrClientResponseTooLarge)
	})

	t.Run("data at maxRPCResponseSize", func(t *testing.T) {
		data := bytes.Repeat([]byte("a"), maxRPCResponseSize)
		got, err := query(t, func(w http.ResponseWriter, r *http.Request) {
			var req rpctypes.RPCRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil {
				return
			}
			// Written as the node writes it, indented, with every field a
			// vm query fills, so the test covers the JSON around the data.
			res := rpctypes.NewRPCSuccessResponse(req.ID, &ctypes.ResultABCIQuery{
				Response: abci.ResponseQuery{
					ResponseBase: abci.ResponseBase{
						Data: data,
						Info: "vm.version=" + strings.Repeat("v", 64),
						Log:  strings.Repeat("l", 256),
					},
					Key:    []byte("vm/qrender"),
					Height: math.MaxInt64,
				},
			})
			_ = rpcserver.WriteRPCResponseHTTP(w, res)
		})
		require.NoError(t, err)
		require.Equal(t, data, got)
	})
}

// TestAcquireRPCSlotBoundsConcurrency pins the semaphore contract:
// (a) cap parallelism, (b) honour ctx cancellation while waiting,
// (c) release frees exactly one slot.
func TestAcquireRPCSlotBoundsConcurrency(t *testing.T) {
	slots := make(chan struct{}, 2)

	rel1, err := acquireRPCSlot(context.Background(), slots)
	if err != nil {
		t.Fatalf("first acquire failed: %v", err)
	}
	rel2, err := acquireRPCSlot(context.Background(), slots)
	if err != nil {
		t.Fatalf("second acquire failed: %v", err)
	}

	// Bucket full — third acquire must block; ctx deadline triggers an
	// orderly cancellation rather than a stuck goroutine.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := acquireRPCSlot(ctx, slots); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded waiting for slot, got %v", err)
	}

	// Release frees a slot — the next acquire succeeds immediately.
	rel1()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel2()
	rel3, err := acquireRPCSlot(ctx2, slots)
	if err != nil {
		t.Fatalf("expected acquire after release, got %v", err)
	}
	rel3()
	rel2()

	// Bucket fully drained — len must be 0 (no slot leak from release fn).
	if len(slots) != 0 {
		t.Fatalf("slot leak: len(slots)=%d, want 0", len(slots))
	}
}

// TestStateErrorSentinelPact pins the message contract between gnoweb's
// ErrClient* sentinels and the substrings feature/state matches on in
// mapClientError. The state package cannot import gnoweb (cycle), so a
// silent rename of either side would route real 404s as generic 500s
// without anyone noticing — this test catches that at build time.
func TestStateErrorSentinelPact(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sentinel error
		substr   string
	}{
		{"package not found", ErrClientPackageNotFound, state.ClientErrPackageNotFound},
		{"file not found", ErrClientFileNotFound, state.ClientErrFileNotFound},
		{"object not found", ErrClientObjectNotFound, state.ClientErrObjectNotFound},
		{"timeout", ErrClientTimeout, state.ClientErrTimeout},
		{"bad request", ErrClientBadRequest, state.ClientErrBadRequest},
		{"response too large", ErrClientResponseTooLarge, state.ClientErrResponseTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(tc.sentinel.Error(), tc.substr) {
				t.Fatalf("sentinel %q does not contain feature/state substring %q — mapClientError will not classify this error correctly",
					tc.sentinel.Error(), tc.substr)
			}
		})
	}
}

// pathsCaller is a JSON-RPC caller that records the abci_query path it is
// sent and answers every query with listing as its data.
type pathsCaller struct {
	queryErr error
	gotData  []byte
	gotPath  string
	listing  string
}

func (p *pathsCaller) SendRequest(_ context.Context, req rpctypes.RPCRequest) (*rpctypes.RPCResponse, error) {
	var params struct {
		Path string `json:"path"`
		Data []byte `json:"data"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return nil, err
	}
	p.gotPath = params.Path
	p.gotData = params.Data

	response := abci.ResponseQuery{ResponseBase: abci.ResponseBase{Data: []byte(p.listing)}}
	if p.queryErr != nil {
		response = sdk.ABCIResponseQueryFromError(p.queryErr)
	}
	result, err := amino.MarshalJSON(&ctypes.ResultABCIQuery{Response: response})
	if err != nil {
		return nil, err
	}
	return &rpctypes.RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result}, nil
}

func (p *pathsCaller) SendBatch(context.Context, rpctypes.RPCRequests) (rpctypes.RPCResponses, error) {
	return nil, errors.New("not implemented")
}

func (p *pathsCaller) Close() error { return nil }

func TestCallQuery(t *testing.T) {
	caller := &pathsCaller{listing: "(false bool)"}
	c := NewRPCClientAdapter(newDiscardLogger(), client.NewRPCClient(caller), "gno.land", 0)
	_, err := c.Call(context.Background(), UserRegistryPath, "ResolveAny", "alice")
	require.NoError(t, err)
	require.Equal(t, "vm/qcall", caller.gotPath)
	require.JSONEq(t, `{"pkg_path":"gno.land/r/sys/users","func":"ResolveAny","args":["alice"]}`, string(caller.gotData))
}

func TestCallUnknownQuery(t *testing.T) {
	caller := &pathsCaller{queryErr: std.ErrUnknownRequest("unknown vm query endpoint qcall")}
	c := NewRPCClientAdapter(newDiscardLogger(), client.NewRPCClient(caller), "gno.land", 0)
	_, err := c.Call(context.Background(), UserRegistryPath, "ResolveAny", "alice")
	require.Equal(t, "vm/qcall", caller.gotPath)
	require.ErrorIs(t, err, ErrClientUnknownQuery)
}

// The node reads qpaths' cap off the query string and silently applies its
// own default (1000) without one, so `limit` must reach it there.
func TestListPathsForwardsLimit(t *testing.T) {
	t.Parallel()

	caller := &pathsCaller{listing: "gno.land/r/demo/a\ngno.land/r/demo/b"}
	c := NewRPCClientAdapter(newDiscardLogger(), client.NewRPCClient(caller), "gno.land", 0)

	paths, err := c.ListPaths(context.Background(), "gno.land/r", 10_000)
	if err != nil {
		t.Fatalf("ListPaths: %v", err)
	}
	if caller.gotPath != "vm/qpaths?limit=10000" {
		t.Fatalf("query path = %q, want %q", caller.gotPath, "vm/qpaths?limit=10000")
	}
	if want := []string{"/r/demo/a", "/r/demo/b"}; strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("paths = %v, want %v (domain-relative)", paths, want)
	}

	// No limit leaves the node's default alone rather than sending `limit=0`.
	if _, err := c.ListPaths(context.Background(), "gno.land/r", 0); err != nil {
		t.Fatalf("ListPaths: %v", err)
	}
	if caller.gotPath != "vm/qpaths" {
		t.Fatalf("query path = %q, want %q", caller.gotPath, "vm/qpaths")
	}
}

// Before ListPaths forwarded its limit, /u/<user> got the node's default of
// 1000 paths per namespace. Forwarding MaxUserContributions must not lower
// that: the page counts what it receives as the total.
func TestUserContributionsKeepNodeDefault(t *testing.T) {
	t.Parallel()

	caller := &pathsCaller{listing: "gno.land/r/alice/a"}
	c := NewRPCClientAdapter(newDiscardLogger(), client.NewRPCClient(caller), "gno.land", 0)
	if _, err := c.ListPaths(context.Background(), "@alice", MaxUserContributions); err != nil {
		t.Fatal(err)
	}
	if caller.gotPath != "vm/qpaths?limit=1000" {
		t.Fatalf("query path = %q, want the node default of 1000", caller.gotPath)
	}
}

func TestValidFileName(t *testing.T) {
	t.Parallel()

	cases := map[string]bool{
		"render.gno":          true,
		"gnomod.toml":         true,
		"README.md":           true,
		"README":              true,
		"LICENSE":             true,
		".gitignore":          true,
		"init":                false, // no dot: vm/qfile reads it as a child package
		".":                   false,
		"..":                  false,
		"../other/render.gno": false,
		"sub/render.gno":      false,
		"/render.gno":         false,
		"render.gno/":         false,
	}
	for name, want := range cases {
		if got := validFileName(name); got != want {
			t.Errorf("validFileName(%q) = %v, want %v", name, got, want)
		}
	}
}

// errCaller answers every abci_query with a node error.
type errCaller struct{ pathsCaller }

func (e *errCaller) SendRequest(_ context.Context, req rpctypes.RPCRequest) (*rpctypes.RPCResponse, error) {
	result, err := amino.MarshalJSON(&ctypes.ResultABCIQuery{
		Response: abci.ResponseQuery{ResponseBase: abci.ResponseBase{Error: abci.StringError("name NoSuchThing not declared")}},
	})
	if err != nil {
		return nil, err
	}
	return &rpctypes.RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result}, nil
}

// Public evals stay within MaxConcurrentRPC, and a quarter of it: with
// every shared slot held, one waits like any query; with every eval slot
// held, pages and gnoweb's own evals (the /u/ user lookup) still query.
func TestEvalSlotsStayUnderTheRPCCap(t *testing.T) {
	t.Parallel()

	newClient := func() *rpcClient {
		return NewRPCClientAdapter(newDiscardLogger(), client.NewRPCClient(&pathsCaller{listing: "(1 int)"}), "gno.land", 4).(*rpcClient)
	}
	hold := func(t *testing.T, slots chan struct{}) {
		t.Helper()
		for range cap(slots) {
			release, err := acquireRPCSlot(context.Background(), slots)
			require.NoError(t, err)
			t.Cleanup(release)
		}
	}

	c := newClient()
	require.Equal(t, 1, cap(c.evalSlots), "a quarter of 4")

	hold(t, c.rpcSlots)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := c.PublicEval(ctx, "r/demo/counter", "Get()")
	require.ErrorIs(t, err, ErrClientTimeout, "an eval must not query past the cap")
	require.Len(t, c.evalSlots, 0, "a waiting eval gives its eval slot back")

	c = newClient()
	hold(t, c.evalSlots)
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err = c.ListPaths(ctx, "gno.land/r/", 0)
	require.NoError(t, err, "pages query while evals hold their slots")
	_, err = c.Call(ctx, UserRegistryPath, "ResolveAny", "alice")
	require.NoError(t, err, "user lookup works while readers hold the eval slots")
}

// A failed public eval is the reader's input: it logs at Debug only,
// without the expression, while other failed queries still log at Error.
func TestFailedEvalLogsAtDebug(t *testing.T) {
	t.Parallel()

	var logs strings.Builder
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	c := NewRPCClientAdapter(logger, client.NewRPCClient(&errCaller{}), "gno.land", 0)

	if _, err := c.PublicEval(context.Background(), "r/demo/counter", "NoSuchThing()"); !errors.Is(err, ErrClientResponse) {
		t.Fatalf("PublicEval error = %v, want ErrClientResponse", err)
	}
	if logs.Len() != 0 {
		t.Fatalf("failed eval logged above Debug: %s", logs.String())
	}

	if _, err := c.Realm(context.Background(), "r/demo/counter", ""); !errors.Is(err, ErrClientResponse) {
		t.Fatalf("Realm error = %v, want ErrClientResponse", err)
	}
	if !strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("failed render not logged at Error: %q", logs.String())
	}
}

func TestClassifyFuncNotDeclared(t *testing.T) {
	_, level, err := classifyQueryError(vm.FuncNotDeclaredError{})
	require.Equal(t, slog.LevelWarn, level)
	require.ErrorIs(t, err, ErrClientObjectNotFound)
}
