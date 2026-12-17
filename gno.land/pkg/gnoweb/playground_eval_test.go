package gnoweb_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// postEval sends one /_/api/eval request for expr from remoteAddr with the
// given extra headers and returns the status.
func postEval(t *testing.T, h http.Handler, expr, remoteAddr string, headers map[string]string) int {
	t.Helper()

	body := fmt.Sprintf(`{"pkg_path":"r/demo/counter","expression":%q}`, expr)
	req := httptest.NewRequest(http.MethodPost, "/_/api/eval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.RemoteAddr = remoteAddr
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr.Code
}

// TestPlaygroundEvalLimiter checks the eval budget and that the client is
// identified the way every other gnoweb limiter identifies it.
func TestPlaygroundEvalLimiter(t *testing.T) {
	t.Parallel()

	newEval := func(t *testing.T, trusted ...string) http.Handler {
		t.Helper()
		cfg := newTestHandlerConfig(t, gnoweb.NewMockClient())
		cfg.StateRateLimitTrustedProxies = trusted
		h, err := gnoweb.NewHTTPHandler(slog.New(slog.DiscardHandler), cfg)
		require.NoError(t, err)
		return h.Playground.EvalHandler()
	}

	countLimited := func(n int, send func(i int) int) (limited int) {
		for i := range n {
			if send(i) == http.StatusTooManyRequests {
				limited++
			}
		}
		return limited
	}

	t.Run("a load and a reload of a dozen getters fit", func(t *testing.T) {
		t.Parallel()
		eval := newEval(t)
		// Each a query of its own, as when the cache has expired.
		limited := countLimited(24, func(i int) int {
			return postEval(t, eval, fmt.Sprintf("Getter%d()", i), "192.0.2.1:1234", nil)
		})
		assert.Zero(t, limited)
	})

	t.Run("cached answers cost no budget", func(t *testing.T) {
		t.Parallel()
		eval := newEval(t)
		limited := countLimited(100, func(int) int {
			return postEval(t, eval, `Render("")`, "192.0.2.1:1234", nil)
		})
		assert.Zero(t, limited)
	})

	t.Run("an untrusted peer is one client", func(t *testing.T) {
		t.Parallel()
		eval := newEval(t)
		limited := countLimited(100, func(i int) int {
			return postEval(t, eval, fmt.Sprintf("Getter%d()", i), "192.0.2.1:1234", map[string]string{
				"X-Real-IP": fmt.Sprintf("10.0.1.%d", i),
			})
		})
		assert.NotZero(t, limited)
	})

	t.Run("readers behind a trusted proxy each get their own bucket", func(t *testing.T) {
		t.Parallel()
		eval := newEval(t, "127.0.0.1/32")
		limited := countLimited(100, func(i int) int {
			return postEval(t, eval, fmt.Sprintf("Getter%d()", i), "127.0.0.1:1234", map[string]string{
				"X-Real-IP": fmt.Sprintf("10.0.1.%d", i),
			})
		})
		assert.Zero(t, limited)
	})
}

// TestPlaygroundEvalErrors checks which client errors reach the reader: the
// chain's answer about the expression does, how the node was reached does not.
func TestPlaygroundEvalErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantBody   string
	}{
		{"chain error", gnoweb.ErrClientPackageNotFound, http.StatusOK, `"error":"package not found"`},
		{"node error", fmt.Errorf("%w: %w", gnoweb.ErrClientResponse, errors.New("r/demo/counter:0:0: name He11o not declared")), http.StatusOK, `"error":"r/demo/counter:0:0: name He11o not declared"`},
		{"transport", fmt.Errorf("%w: Post \"http://127.0.0.1:26991\": connection refused", gnoweb.ErrClientBadRequest), http.StatusBadGateway, "unavailable"},
		{"timeout", gnoweb.ErrClientTimeout, http.StatusGatewayTimeout, "did not answer the evaluation in time"},
		{"deadline", context.DeadlineExceeded, http.StatusGatewayTimeout, "did not answer the evaluation in time"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := &stubClient{evalFunc: func(context.Context, string, string) ([]byte, error) {
				return nil, tc.err
			}}
			h, err := gnoweb.NewHTTPHandler(slog.New(slog.DiscardHandler), newTestHandlerConfig(t, client))
			require.NoError(t, err)

			body := `{"pkg_path":"r/demo/counter","expression":"Render(\"\")"}`
			req := httptest.NewRequest(http.MethodPost, "/_/api/eval", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rr := httptest.NewRecorder()
			h.Playground.EvalHandler().ServeHTTP(rr, req)

			assert.Equal(t, tc.wantStatus, rr.Code)
			assert.Contains(t, rr.Body.String(), tc.wantBody)
			assert.NotContains(t, rr.Body.String(), "127.0.0.1")
		})
	}
}

// TestPlaygroundEvalTreeAsText checks that a tree the node will not send is
// answered as text: vm/qeval has no export guards, and every node has it.
func TestPlaygroundEvalTreeAsText(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
	}{
		{"too large", fmt.Errorf("%w: rejected by node export size guard", gnoweb.ErrClientResponseTooLarge)},
		{"older node", fmt.Errorf("%w: unknown request error", gnoweb.ErrClientUnknownQuery)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := &stubClient{
				evalJSONFunc: func(context.Context, string, string) ([]byte, error) {
					return nil, tc.err
				},
				evalFunc: func(context.Context, string, string) ([]byte, error) {
					return []byte("(slice[(0 int)] []int)"), nil
				},
			}
			h, err := gnoweb.NewHTTPHandler(slog.New(slog.DiscardHandler), newTestHandlerConfig(t, client))
			require.NoError(t, err)

			body := `{"pkg_path":"r/demo/counter","expression":"make([]int, 40000)","format":"tree"}`
			req := httptest.NewRequest(http.MethodPost, "/_/api/eval", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rr := httptest.NewRecorder()
			h.Playground.EvalHandler().ServeHTTP(rr, req)

			assert.Equal(t, http.StatusOK, rr.Code)
			assert.JSONEq(t, `{"result":"(slice[(0 int)] []int)"}`, rr.Body.String())
		})
	}
}
