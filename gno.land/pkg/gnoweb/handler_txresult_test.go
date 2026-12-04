package gnoweb_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/feature/omnisearch"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/indexer"
	"github.com/gnolang/gno/gnovm/pkg/doc"
)

// txStub is an indexer that can also answer the tx-result endpoint.
type txStub struct {
	stubIndexer
	tip      int
	res      *indexer.Result // what a call or a hash finds; nil is not found
	err      error
	gotAfter atomic.Int64
	// block, when set, holds each query until it is closed.
	block chan struct{}
}

func (s *txStub) LatestBlockHeight(context.Context) (int, error) { return s.tip, nil }

func (s *txStub) CallAfter(_ context.Context, _, _, _ string, after int) (*indexer.Result, error) {
	s.gotAfter.Store(int64(after))
	return s.found()
}

func (s *txStub) ResultByHash(context.Context, string) (*indexer.Result, error) { return s.found() }

func (s *txStub) found() (*indexer.Result, error) {
	if s.block != nil {
		<-s.block
	}
	switch {
	case s.err != nil:
		return nil, s.err
	case s.res == nil:
		return nil, fmt.Errorf("call %w", indexer.ErrNotFound)
	}
	return s.res, nil
}

const (
	testCaller = "g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5"
	// A base64 SHA-256, as gnokey prints it.
	testHash = "3aA2Y3mUiCvfKVzHDf/iNVaGMLO3i1GNMGwjxruRuDY="
)

func newTxResultHandler(t *testing.T, idx omnisearch.Indexer) *gnoweb.HTTPHandler {
	t.Helper()
	client := gnoweb.NewMockClient(&gnoweb.MockPackage{
		Domain: "gno.land",
		Path:   "/r/demo/dao",
		Files:  map[string]string{"dao.gno": "package dao"},
		Functions: []*doc.JSONFunc{
			{Name: "Vote", Crossing: true, Params: []*doc.JSONField{{Name: "cur", Type: "realm"}, {Name: "id", Type: "int"}}},
			{Name: "Get", Params: []*doc.JSONField{{Name: "id", Type: "int"}}},
		},
	})
	client.Height = 5000
	cfg := newTestHandlerConfig(t, client)
	cfg.Indexer = idx
	h, err := gnoweb.NewHTTPHandler(slog.New(slog.DiscardHandler), cfg)
	require.NoError(t, err)
	return h
}

func postTxResult(t *testing.T, h http.Handler, body string) (int, map[string]any) {
	t.Helper()
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/_/api/tx-result", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rr, req)
	var out map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &out), rr.Body.String())
	return rr.Code, out
}

// A vote on gno.land/r/demo/dao, failed for a reason longer than the cap.
func failedVote() *indexer.Result {
	r := &indexer.Result{Tx: indexer.Tx{Hash: testHash, Height: 5001, GasUsed: 7, Messages: make([]indexer.Message, 1)}}
	r.Messages[0].Value.Type = "MsgCall"
	r.Messages[0].Value.PkgPath, r.Messages[0].Value.Func = "gno.land/r/demo/dao", "Vote"
	r.GasFee.Amount, r.GasFee.Denom = 1000000, "ugnot"
	r.Response.Error = "a" + strings.Repeat("é", 400) // 801 bytes, cut inside a rune
	return r
}

func TestTxResult(t *testing.T) {
	t.Parallel()

	call := `{"caller":"` + testCaller + `","path":"gno.land/r/demo/dao","func":"Vote","after":4990}`
	hash := `{"hash":"` + testHash + `","path":"gno.land/r/demo/dao","func":"Vote"}`

	t.Run("an empty body answers the higher of the node's and the indexer's heights", func(t *testing.T) {
		t.Parallel()
		_, body := postTxResult(t, newTxResultHandler(t, &txStub{tip: 4990}).TxResult, `{}`)
		assert.EqualValues(t, 5000, body["height"])
		_, body = postTxResult(t, newTxResultHandler(t, &txStub{tip: 5010}).TxResult, `{}`)
		assert.EqualValues(t, 5010, body["height"])
	})

	t.Run("a call not in the indexer yet", func(t *testing.T) {
		t.Parallel()
		idx := &txStub{}
		code, body := postTxResult(t, newTxResultHandler(t, idx).TxResult, call)
		assert.Equal(t, http.StatusOK, code)
		assert.Empty(t, body)
		assert.EqualValues(t, 4990, idx.gotAfter.Load())
	})

	t.Run("a call watched for long looks in the indexer's last window", func(t *testing.T) {
		t.Parallel()
		idx := &txStub{tip: 7000}
		postTxResult(t, newTxResultHandler(t, idx).TxResult, call)
		assert.EqualValues(t, 7000-indexer.CallWindow, idx.gotAfter.Load())
	})

	t.Run("a failed call carries its reason, cut", func(t *testing.T) {
		t.Parallel()
		code, body := postTxResult(t, newTxResultHandler(t, &txStub{res: failedVote()}).TxResult, call)
		require.Equal(t, http.StatusOK, code)
		tx := body["tx"].(map[string]any)
		assert.Equal(t, false, tx["success"])
		assert.EqualValues(t, 5001, tx["height"])
		assert.Equal(t, "1 GNOT", tx["fee"])
		assert.Equal(t, "a"+strings.Repeat("é", 255)+"…", tx["error"])
	})

	t.Run("a success carries no reason", func(t *testing.T) {
		t.Parallel()
		ok := failedVote()
		ok.Success = true
		ok.GasFee.Amount = 122971
		_, body := postTxResult(t, newTxResultHandler(t, &txStub{res: ok}).TxResult, hash)
		tx := body["tx"].(map[string]any)
		assert.Equal(t, true, tx["success"])
		assert.NotContains(t, tx, "error")
		assert.Equal(t, "0.122971 GNOT", tx["fee"])
	})

	t.Run("a hash must call the card's function", func(t *testing.T) {
		t.Parallel()
		h := newTxResultHandler(t, &txStub{res: failedVote()}).TxResult
		code, body := postTxResult(t, h, `{"hash":"`+testHash+`","path":"gno.land/r/demo/dao","func":"Propose"}`)
		assert.Equal(t, http.StatusUnprocessableEntity, code)
		assert.Equal(t, "This transaction does not call Propose.", body["error"])
	})

	t.Run("the indexer failing is a bad gateway", func(t *testing.T) {
		t.Parallel()
		code, _ := postTxResult(t, newTxResultHandler(t, &txStub{err: errors.New("down")}).TxResult, hash)
		assert.Equal(t, http.StatusBadGateway, code)
	})

	for name, body := range map[string]string{
		"a key name":     `{"caller":"mykey","path":"gno.land/r/demo/dao","func":"Vote"}`,
		"a bad checksum": `{"caller":"g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf6","path":"gno.land/r/demo/dao","func":"Vote"}`,
		"no path":        `{"caller":"` + testCaller + `","func":"Vote"}`,
		"no func":        `{"hash":"` + testHash + `","path":"gno.land/r/demo/dao"}`,
		"a negative one": `{"caller":"` + testCaller + `","path":"gno.land/r/demo/dao","func":"Vote","after":-1}`,
		"a long body":    `{"caller":"` + testCaller + `","path":"` + strings.Repeat("a", 2000) + `","func":"Vote"}`,
		"a short hash":   `{"hash":"abc","path":"gno.land/r/demo/dao","func":"Vote"}`,
		"a hex hash":     `{"hash":"` + strings.Repeat("ab", 32) + `","path":"gno.land/r/demo/dao","func":"Vote"}`,
		"not JSON":       `caller=` + testCaller,
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			t.Parallel()
			h := newTxResultHandler(t, &txStub{err: errors.New("never asked")}).TxResult
			code, _ := postTxResult(t, h, body)
			assert.Equal(t, http.StatusBadRequest, code)
		})
	}
}

func TestTxResultRefusesOtherSitesAndForms(t *testing.T) {
	t.Parallel()

	h := newTxResultHandler(t, &txStub{}).TxResult
	for name, req := range map[string]*http.Request{
		"a GET":       httptest.NewRequest(http.MethodGet, "/_/api/tx-result", nil),
		"a form post": httptest.NewRequest(http.MethodPost, "/_/api/tx-result", strings.NewReader(`{}`)),
		"another site": func() *http.Request {
			r := httptest.NewRequest(http.MethodPost, "/_/api/tx-result", strings.NewReader(`{}`))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Sec-Fetch-Site", "cross-site")
			return r
		}(),
	} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		assert.GreaterOrEqual(t, rr.Code, 400, name)
		assert.Less(t, rr.Code, 500, name)
	}
}

// A crowd of watchers holds a few of the indexer client's slots, never all:
// the rest is search's.
func TestTxResultCapsConcurrentQueries(t *testing.T) {
	t.Parallel()

	idx := &txStub{block: make(chan struct{})}
	h := newTxResultHandler(t, idx).TxResult
	call := `{"caller":"` + testCaller + `","path":"gno.land/r/demo/dao","func":"Vote","after":1}`

	codes := make(chan int, 10)
	for range 10 {
		go func() {
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/_/api/tx-result", strings.NewReader(call))
			req.Header.Set("Content-Type", "application/json")
			h.ServeHTTP(rr, req)
			codes <- rr.Code
		}()
	}
	// The six that find no slot answer at once; the four holding one wait.
	busy := 0
	for range 6 {
		if <-codes == http.StatusServiceUnavailable {
			busy++
		}
	}
	close(idx.block)
	for range 4 {
		assert.Equal(t, http.StatusOK, <-codes)
	}
	assert.Equal(t, 6, busy)
}

// The block is served on a call card only when gnoweb can answer for it.
func TestHelpWatchesCallsOnlyWithAnIndexer(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		indexer omnisearch.Indexer
		want    bool
	}{
		"no indexer":                 {nil, false},
		"an indexer without results": {stubIndexer{}, false},
		"an indexer with results":    {&txStub{}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newTxResultHandler(t, tc.indexer)
			assert.Equal(t, tc.want, h.TxResult != nil)

			body := serveGet(h, "/r/demo/dao$help").Body.String()
			blocks := strings.Count(body, `data-action-function-target="tx-result"`)
			if !tc.want {
				assert.Zero(t, blocks)
				return
			}
			// Vote is a call; Get is read-only, with no transaction to follow.
			assert.Equal(t, 1, blocks)
			vote := body[strings.Index(body, `data-action-function-name-value="Vote"`):strings.Index(body, `data-action-function-name-value="Get"`)]
			assert.Contains(t, vote, `data-action-function-target="tx-result"`)
		})
	}
}
