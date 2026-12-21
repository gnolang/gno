package playground

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// funcClient answers Eval with fn and EvalJSON with jsonFn, and counts the
// calls.
type funcClient struct {
	stubClient
	calls  atomic.Int32
	fn     func(ctx context.Context, pkgPath, expr string) ([]byte, error)
	jsonFn func(ctx context.Context, pkgPath, expr string) ([]byte, error)
}

func (c *funcClient) Eval(ctx context.Context, pkgPath, expr string) ([]byte, error) {
	c.calls.Add(1)
	return c.fn(ctx, pkgPath, expr)
}

func (c *funcClient) EvalJSON(ctx context.Context, pkgPath, expr string) ([]byte, error) {
	c.calls.Add(1)
	return c.jsonFn(ctx, pkgPath, expr)
}

func serveEvalJSON(t *testing.T, h *Handler, pkgPath, expr string) (int, evalResponse) {
	t.Helper()

	return serveEval(t, h, evalRequest{PkgPath: pkgPath, Expression: expr})
}

func serveEval(t *testing.T, h *Handler, er evalRequest) (int, evalResponse) {
	t.Helper()

	rr := httptest.NewRecorder()
	h.EvalHandler().ServeHTTP(rr, newEvalRequest(t, er))
	return decodeEval(t, rr)
}

func newEvalRequest(t *testing.T, er evalRequest) *http.Request {
	t.Helper()

	body, err := json.Marshal(er)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/_/api/eval", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func decodeEval(t *testing.T, rr *httptest.ResponseRecorder) (int, evalResponse) {
	t.Helper()

	var resp evalResponse
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp))
	return rr.Code, resp
}

func TestEvalCache(t *testing.T) {
	t.Parallel()

	t.Run("answers are reused, per package and expression", func(t *testing.T) {
		t.Parallel()
		c := &funcClient{fn: func(_ context.Context, p, e string) ([]byte, error) {
			return []byte(p + "." + e), nil
		}}
		h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger()})

		for range 3 {
			_, resp := serveEvalJSON(t, h, "r/a", "X()")
			assert.Equal(t, "r/a.X()", resp.Result)
		}
		_, resp := serveEvalJSON(t, h, "r/a", "Y()")
		assert.Equal(t, "r/a.Y()", resp.Result)
		_, resp = serveEvalJSON(t, h, "r/b", "X()")
		assert.Equal(t, "r/b.X()", resp.Result)
		assert.EqualValues(t, 3, c.calls.Load())
	})

	t.Run("chain errors are reused, node failures are not", func(t *testing.T) {
		t.Parallel()
		c := &funcClient{fn: func(_ context.Context, _, e string) ([]byte, error) {
			if e == "Bad()" {
				return nil, fmt.Errorf("name Bad not declared")
			}
			return nil, fmt.Errorf("%w: refused", ErrEvalUnavailable)
		}}
		h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger()})

		for range 2 {
			code, _ := serveEvalJSON(t, h, "r/a", "Bad()")
			assert.Equal(t, http.StatusOK, code)
		}
		assert.EqualValues(t, 1, c.calls.Load())
		for range 2 {
			code, _ := serveEvalJSON(t, h, "r/a", "Down()")
			assert.Equal(t, http.StatusBadGateway, code)
		}
		assert.EqualValues(t, 3, c.calls.Load())
	})

	t.Run("concurrent readers share one query", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		c := &funcClient{fn: func(context.Context, string, string) ([]byte, error) {
			<-release
			return []byte("ok"), nil
		}}
		h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger()})

		// Only ServeHTTP runs off the test goroutine: requests are built and
		// answers checked here, as require may only stop this goroutine.
		const readers = 8
		var wg sync.WaitGroup
		recs := make([]*httptest.ResponseRecorder, readers)
		for i := range readers {
			req := newEvalRequest(t, evalRequest{PkgPath: "r/a", Expression: "X()"})
			recs[i] = httptest.NewRecorder()
			wg.Go(func() { h.EvalHandler().ServeHTTP(recs[i], req) })
		}
		// Let every reader join the flight before it lands.
		require.Eventually(t, func() bool { return c.calls.Load() == 1 }, time.Second, time.Millisecond)
		time.Sleep(20 * time.Millisecond)
		close(release)
		wg.Wait()

		assert.EqualValues(t, 1, c.calls.Load())
		for _, rr := range recs {
			code, resp := decodeEval(t, rr)
			assert.Equal(t, http.StatusOK, code)
			assert.Equal(t, "ok", resp.Result)
		}
	})
}

func TestEvalTree(t *testing.T) {
	t.Parallel()

	serve := func(h *Handler, format, expr string) (int, evalResponse) {
		return serveEval(t, h, evalRequest{PkgPath: "r/a", Expression: expr, Format: format})
	}
	newClient := func() *funcClient {
		return &funcClient{
			fn: func(context.Context, string, string) ([]byte, error) { return []byte("(true bool)"), nil },
			jsonFn: func(_ context.Context, _, e string) ([]byte, error) {
				switch e {
				case "Odd()":
					return []byte(`{"results":[{"T":{"@type":"/gno.Unknown"}}]}`), nil
				case "Big()":
					return nil, fmt.Errorf("%w: rejected by node export size guard", ErrEvalTooLarge)
				case "Old()":
					return nil, fmt.Errorf("%w: unknown request error", ErrEvalUnknownQuery)
				case "Bad()":
					return nil, fmt.Errorf("name Bad not declared")
				}
				return []byte(`{"results":[{"T":{"@type":"/gno.PrimitiveType","value":"4"},"N":"AQAAAAAAAAA="}]}`), nil
			},
		}
	}

	t.Run("a tree is answered as html", func(t *testing.T) {
		t.Parallel()
		h := New(Deps{Packages: &stubPackages{}, Client: newClient(), Logger: discardLogger()})
		code, resp := serve(h, evalFormatTree, "F()")
		require.Equal(t, http.StatusOK, code)
		assert.Empty(t, resp.Result)
		assert.Contains(t, resp.HTML, `data-value="true"`)
	})

	t.Run("a tree that does not decode is answered as text", func(t *testing.T) {
		t.Parallel()
		c := newClient()
		h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger()})
		_, resp := serve(h, evalFormatTree, "Odd()")
		assert.Empty(t, resp.HTML)
		assert.Equal(t, "(true bool)", resp.Result)
		assert.EqualValues(t, 2, c.calls.Load())
	})

	for _, expr := range []string{"Big()", "Old()"} {
		t.Run("a tree the node would not send is answered as text: "+expr, func(t *testing.T) {
			t.Parallel()
			c := newClient()
			h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger()})
			_, resp := serve(h, evalFormatTree, expr)
			assert.Empty(t, resp.HTML)
			assert.Empty(t, resp.Error)
			assert.Equal(t, "(true bool)", resp.Result)
			assert.EqualValues(t, 2, c.calls.Load())
		})
	}

	t.Run("a chain error on a tree is not asked again as text", func(t *testing.T) {
		t.Parallel()
		c := newClient()
		h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger()})
		_, resp := serve(h, evalFormatTree, "Bad()")
		assert.Equal(t, "name Bad not declared", resp.Error)
		assert.EqualValues(t, 1, c.calls.Load())
	})

	t.Run("text and tree are cached apart", func(t *testing.T) {
		t.Parallel()
		c := newClient()
		h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger()})
		_, text := serve(h, "", "F()")
		_, tree := serve(h, evalFormatTree, "F()")
		assert.Equal(t, "(true bool)", text.Result)
		assert.NotEmpty(t, tree.HTML)
		assert.EqualValues(t, 2, c.calls.Load())
	})

	t.Run("an unknown format is refused", func(t *testing.T) {
		t.Parallel()
		c := newClient()
		h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger()})
		code, resp := serve(h, "xml", "F()")
		assert.Equal(t, http.StatusBadRequest, code)
		assert.Equal(t, "unknown format", resp.Error)
		assert.Zero(t, c.calls.Load())
	})
}

func TestEvalResultCap(t *testing.T) {
	t.Parallel()

	// A multi-byte rune straddles the cap, so the cut must back off to its start.
	big := strings.Repeat("a", maxEvalResultBytes-1) + "é" + strings.Repeat("b", 1000)
	c := &funcClient{fn: func(context.Context, string, string) ([]byte, error) {
		return []byte(big), nil
	}}
	h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger()})

	code, resp := serveEvalJSON(t, h, "r/a", "Big()")
	require.Equal(t, http.StatusOK, code)
	head, marker, ok := strings.Cut(resp.Result, "\n… (truncated")
	require.True(t, ok, "missing truncation marker")
	assert.Equal(t, strings.Repeat("a", maxEvalResultBytes-1), head)
	assert.Contains(t, marker, fmt.Sprintf("of %d bytes shown", len(big)))

	small := &funcClient{fn: func(context.Context, string, string) ([]byte, error) {
		return []byte("(1 int)"), nil
	}}
	_, resp = serveEvalJSON(t, New(Deps{Packages: &stubPackages{}, Client: small, Logger: discardLogger()}), "r/a", "One()")
	assert.Equal(t, "(1 int)", resp.Result)
}

// TestCapEvalResultQuoted checks a cut string result is still one, which
// Preview reads as the text, wherever the cap falls in an escape.
func TestCapEvalResultQuoted(t *testing.T) {
	t.Parallel()

	for _, esc := range []string{`\"`, `\\`, `\n`, `\x80`, `\u2028`, `\U0010ffff`, "é"} {
		for pad := range 12 {
			result := `("` + strings.Repeat("a", maxEvalResultBytes-2-pad) + strings.Repeat(esc, 20) + `" string)`

			got := capEvalResult([]byte(result))
			lit, ok := strings.CutSuffix(strings.TrimPrefix(got, "("), " string)")
			require.True(t, ok, "%s, %d: %.40q", esc, pad, got[len(got)-40:])
			text, err := strconv.Unquote(lit)
			require.NoError(t, err, "%s, %d", esc, pad)
			assert.Contains(t, text, "\n… (truncated: first ", "%s, %d", esc, pad)
			assert.Contains(t, text, fmt.Sprintf("of %d bytes shown)", len(result)), "%s, %d", esc, pad)
			assert.LessOrEqual(t, len(text), maxEvalResultBytes+64, "%s, %d", esc, pad)
		}
	}

	// A result just over the cap, by less than its closing " string) or by
	// more, is cut inside the literal too.
	for over := 1; over <= 12; over++ {
		result := `("` + strings.Repeat("a", maxEvalResultBytes+over-len(`("" string)`)) + `" string)`
		got := capEvalResult([]byte(result))
		lit, ok := strings.CutSuffix(strings.TrimPrefix(got, "("), " string)")
		require.True(t, ok, "%d: %.40q", over, got[len(got)-40:])
		_, err := strconv.Unquote(lit)
		require.NoError(t, err, "%d", over)
	}

	// The literal ends before the cap: the result is several values.
	several := `("a" string)` + "\n" + `("` + strings.Repeat("b", maxEvalResultBytes) + `" string)`
	head, _, ok := strings.Cut(capEvalResult([]byte(several)), "\n… (truncated")
	require.True(t, ok)
	assert.Len(t, head, maxEvalResultBytes)
}

func TestEvalDeadline(t *testing.T) {
	t.Parallel()

	// serve answers one eval, failing fast instead of hanging when no
	// deadline ends it. Only the handler runs off the test goroutine: t
	// must not be used there, and a goroutine left behind by a failure
	// writes to its own recorder only.
	serve := func(t *testing.T, h *Handler) (int, evalResponse) {
		t.Helper()
		req := newEvalRequest(t, evalRequest{PkgPath: "r/a", Expression: "Slow()"})
		rr := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.EvalHandler().ServeHTTP(rr, req)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("the eval did not end at its deadline")
		}
		return decodeEval(t, rr)
	}

	t.Run("the reader is answered when the node ignores the deadline", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })
		c := &funcClient{fn: func(context.Context, string, string) ([]byte, error) {
			<-release
			return nil, nil
		}}
		h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger(), Timeout: 20 * time.Millisecond})

		code, resp := serve(t, h)
		assert.Equal(t, http.StatusGatewayTimeout, code)
		assert.Equal(t, ErrEvalTimeout.Error(), resp.Error)
	})

	t.Run("the node query has its own deadline", func(t *testing.T) {
		t.Parallel()
		returned := make(chan struct{})
		c := &funcClient{fn: func(ctx context.Context, _, _ string) ([]byte, error) {
			defer close(returned)
			<-ctx.Done()
			return nil, fmt.Errorf("%w: %w", ErrEvalTimeout, ctx.Err())
		}}
		h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger(), Timeout: 20 * time.Millisecond})

		code, resp := serve(t, h)
		assert.Equal(t, http.StatusGatewayTimeout, code)
		assert.Equal(t, ErrEvalTimeout.Error(), resp.Error)
		select {
		case <-returned:
		case <-time.After(5 * time.Second):
			t.Fatal("the detached node query never ended")
		}
	})

	t.Run("a tree's text fallback has its own deadline", func(t *testing.T) {
		t.Parallel()
		const timeout = 200 * time.Millisecond
		c := &funcClient{
			jsonFn: func(context.Context, string, string) ([]byte, error) {
				time.Sleep(timeout * 6 / 10)
				return nil, fmt.Errorf("%w: rejected by node export size guard", ErrEvalTooLarge)
			},
			fn: func(ctx context.Context, _, _ string) ([]byte, error) {
				select {
				case <-time.After(timeout / 2):
					return []byte("(5 int)"), nil
				case <-ctx.Done():
					return nil, fmt.Errorf("%w: %w", ErrEvalTimeout, ctx.Err())
				}
			},
		}
		h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger(), Timeout: timeout})
		req := evalRequest{PkgPath: "r/a", Expression: "Slow()", Format: evalFormatTree}

		// Both queries outlast the first reader, but the text one ends in
		// time and answers the next reader.
		code, _ := serveEval(t, h, req)
		assert.Equal(t, http.StatusGatewayTimeout, code)
		code, resp := serveEval(t, h, req)
		assert.Equal(t, http.StatusOK, code)
		assert.Equal(t, "(5 int)", resp.Result)
		assert.EqualValues(t, 2, c.calls.Load())
	})
}

// TestEvalPanic checks a client that panics answers 502, and that nothing
// keeps the panic as an answer: the query runs on a goroutine of its own,
// where an unrecovered panic stops gnoweb.
func TestEvalPanic(t *testing.T) {
	t.Parallel()

	c := &funcClient{fn: func(context.Context, string, string) ([]byte, error) { panic("boom") }}
	h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger()})
	for range 2 {
		code, resp := serveEvalJSON(t, h, "r/a", "X()")
		assert.Equal(t, http.StatusBadGateway, code)
		assert.Equal(t, ErrEvalUnavailable.Error(), resp.Error)
	}
	assert.EqualValues(t, 2, c.calls.Load(), "a panic is not cached")
}

// TestEvalInFlightCap checks that evals whose readers left stop piling up
// behind a busy node: past 128, one is unavailable at once.
func TestEvalInFlightCap(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	answer := sync.OnceFunc(func() { close(release) })
	defer answer()
	c := &funcClient{fn: func(context.Context, string, string) ([]byte, error) {
		<-release
		return []byte("ok"), nil
	}}
	h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger(), Timeout: 2 * time.Second})

	for i := range maxEvalsInFlight {
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // the reader leaves; its query keeps waiting on the node
		req := newEvalRequest(t, evalRequest{PkgPath: "r/a", Expression: fmt.Sprintf("X%d()", i)}).WithContext(ctx)
		h.EvalHandler().ServeHTTP(httptest.NewRecorder(), req)
	}
	require.Eventually(t, func() bool { return c.calls.Load() == maxEvalsInFlight }, time.Second, time.Millisecond)

	code, resp := serveEvalJSON(t, h, "r/a", "Over()")
	assert.Equal(t, http.StatusBadGateway, code)
	assert.Equal(t, ErrEvalUnavailable.Error(), resp.Error)
	assert.EqualValues(t, maxEvalsInFlight, c.calls.Load())

	// Once the node answers, every slot comes back.
	answer()
	require.Eventually(t, func() bool { return len(h.evalsInFlight) == 0 }, time.Second, time.Millisecond)
	code, resp = serveEvalJSON(t, h, "r/a", "After()")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "ok", resp.Result)
}

// TestEvalDroppedJoiner checks that a reader who drops a request for an eval
// in flight, before its body ends, is let go at once rather than when the
// eval answers.
func TestEvalDroppedJoiner(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	c := &funcClient{fn: func(context.Context, string, string) ([]byte, error) {
		<-release
		return []byte("ok"), nil
	}}
	// A deadline far past the waits below: only the reader leaving can end
	// its request in time.
	h := New(Deps{Packages: &stubPackages{}, Client: c, Logger: discardLogger(), Timeout: time.Minute})
	var active atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		active.Add(1)
		defer active.Add(-1)
		h.EvalHandler().ServeHTTP(w, r)
	}))
	defer srv.Close()
	defer close(release) // answer before Close waits on the handlers

	send := func(req string) net.Conn {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		require.NoError(t, err)
		_, err = conn.Write([]byte(req))
		require.NoError(t, err)
		return conn
	}
	body := `{"pkg_path":"r/a","expression":"X()"}`
	head := "POST / HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\n"
	leader := send(head + fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body))
	defer leader.Close()
	require.Eventually(t, func() bool { return c.calls.Load() == 1 }, time.Second, time.Millisecond)

	// The same expression in a chunked body that never ends, then gone.
	joiner := send(head + fmt.Sprintf("Transfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\n", len(body), body))
	require.Eventually(t, func() bool { return active.Load() == 2 }, time.Second, time.Millisecond)
	joiner.Close()
	assert.Eventually(t, func() bool { return active.Load() == 1 }, 2*time.Second, 10*time.Millisecond)
	assert.EqualValues(t, 1, c.calls.Load())
}
