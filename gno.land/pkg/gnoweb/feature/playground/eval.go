package playground

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb/feature/state"
)

const (
	// maxEvalBodyBytes caps the eval request body to guard against memory
	// exhaustion from oversized JSON payloads.
	maxEvalBodyBytes = 1 << 20 // 1 MiB

	// maxEvalPkgPathLen and maxEvalExpressionLen bound the eval request fields
	// well below maxEvalBodyBytes, rejecting oversized requests before they are
	// forwarded to the RPC node. Legitimate values are far smaller.
	maxEvalPkgPathLen    = 1024
	maxEvalExpressionLen = 64 * 1024

	// maxEvalResultBytes caps the result returned to the reader, far above
	// what a preview shows; the rest is cut with a visible marker.
	maxEvalResultBytes = 64 << 10 // 64 KiB

	// maxEvalTreeBytes caps a result shown as a tree, whose markup repeats
	// each value; a larger one is answered as text.
	maxEvalTreeBytes = 4 * maxEvalResultBytes

	// evalFormatTree asks for the result as the state explorer's tree.
	evalFormatTree = "tree"

	// evalCutMarker ends a cut result, with the bytes kept and the total.
	evalCutMarker = state.CutMarker

	// evalCacheTTL is how long an answer is reused. The chain moves one block
	// at a time, so a few seconds keeps previews current while every reader
	// of a popular Actions page costs the node one query per function.
	evalCacheTTL = 3 * time.Second

	// evalCacheSize bounds the cached answers; with the result, tree and
	// expression caps above, it bounds the cache to under 100 MiB.
	evalCacheSize = 256

	// maxEvalsInFlight bounds the evals started and not answered, those
	// querying the node and those queued for one of the client's eval
	// slots. One waits up to Deps.Timeout per node query, even after its
	// reader left;
	// past this count an eval is unavailable at once instead of holding
	// its expression until then.
	maxEvalsInFlight = 128

	// defaultEvalTimeout bounds an eval when Deps.Timeout is not set; it is
	// gnoweb's default page deadline.
	defaultEvalTimeout = 30 * time.Second
)

// The errors a ClientAdapter wraps when an eval failed for a reason that
// says nothing about the expression. serveEval answers them with a generic
// message, never the transport detail.
var (
	ErrEvalUnavailable = errors.New("the node is unavailable, try again later")
	ErrEvalTimeout     = errors.New("the node did not answer the evaluation in time")
)

// ErrEvalTooLarge is what a ClientAdapter wraps when the node would not send
// the result, too large or nested too deep. A tree's result is then asked for
// as text, which vm/qeval sends without qeval_json's export guards.
var ErrEvalTooLarge = errors.New("the result is too large")

// ErrEvalUnknownQuery is what a ClientAdapter wraps when the node has no such
// query, an older node without vm/qeval_json.
var ErrEvalUnknownQuery = errors.New("the node has no such query")

// EvalHandler returns the http.Handler for POST /_/api/eval.
func (h *Handler) EvalHandler() http.Handler {
	return http.HandlerFunc(h.serveEval)
}

// evalRequest is the JSON request body for the eval endpoint.
type evalRequest struct {
	PkgPath    string `json:"pkg_path"`
	Expression string `json:"expression"`
	Format     string `json:"format,omitempty"`
}

// evalResponse is the JSON response for the eval endpoint.
type evalResponse struct {
	Result string `json:"result,omitempty"`
	HTML   string `json:"html,omitempty"`
	Error  string `json:"error,omitempty"`
}

// serveEval answers POST /_/api/eval. An expression that fails on the chain
// is a 200 with {error}: the request was served, its answer is the error.
// Every other status says gnoweb or the node could not answer.
func (h *Handler) serveEval(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, evalResponse{Error: "method not allowed"})
		return
	}

	// A JSON body makes a cross-site fetch need a preflight gnoweb never
	// approves. Origin is not read: a proxy may rewrite the Host it would match.
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, evalResponse{Error: "the body must be application/json"})
		return
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		writeJSON(w, http.StatusForbidden, evalResponse{Error: "cross-origin request refused"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxEvalBodyBytes)

	// Read to the end: net/http only notices a reader who left once the body
	// is consumed, and the eval below may wait on a query in flight.
	body, err := io.ReadAll(r.Body)
	if errors.As(err, new(*http.MaxBytesError)) {
		writeJSON(w, http.StatusRequestEntityTooLarge, evalResponse{Error: "request body is too large"})
		return
	}
	var req evalRequest
	if err != nil || json.Unmarshal(body, &req) != nil {
		writeJSON(w, http.StatusBadRequest, evalResponse{Error: "invalid request body"})
		return
	}

	if req.PkgPath == "" || req.Expression == "" {
		writeJSON(w, http.StatusBadRequest, evalResponse{Error: "pkg_path and expression are required"})
		return
	}

	if len(req.PkgPath) > maxEvalPkgPathLen || len(req.Expression) > maxEvalExpressionLen {
		writeJSON(w, http.StatusBadRequest, evalResponse{Error: "pkg_path or expression is too long"})
		return
	}

	if req.Format != "" && req.Format != evalFormatTree {
		writeJSON(w, http.StatusBadRequest, evalResponse{Error: "unknown format"})
		return
	}

	pkgPath := RelPath(h.deps.Domain, req.PkgPath)
	key := evalKey(req.Format, pkgPath, req.Expression)

	// Only a query that reaches the node is charged: a cached answer costs
	// nothing, so readers behind one address (a proxy gnoweb is not told
	// to trust) do not drain their shared budget on a popular page.
	if _, ok := h.cachedEval(key); !ok && h.deps.Limiter != nil && !h.deps.Limiter.AllowRequest(r) {
		writeJSON(w, http.StatusTooManyRequests, evalResponse{Error: "rate limit exceeded, please slow down"})
		return
	}

	h.deps.Logger.Debug("playground eval", "pkg_path", pkgPath)

	ctx, cancel := context.WithTimeout(r.Context(), h.deps.Timeout)
	defer cancel()

	start := time.Now()
	a := h.eval(ctx, key, pkgPath, req.Expression, req.Format == evalFormatTree)
	took := time.Since(start)

	h.deps.Logger.Debug("playground eval result", "took", took, "error", a.err)

	switch {
	case a.err == nil:
		writeJSON(w, http.StatusOK, evalResponse{Result: a.result, HTML: a.html})
	case errors.Is(a.err, ErrEvalTimeout):
		writeJSON(w, http.StatusGatewayTimeout, evalResponse{Error: ErrEvalTimeout.Error()})
	case errors.Is(a.err, ErrEvalUnavailable):
		writeJSON(w, http.StatusBadGateway, evalResponse{Error: ErrEvalUnavailable.Error()})
	default:
		writeJSON(w, http.StatusOK, evalResponse{Error: a.err.Error()})
	}
}

// evalAnswer is what the node answered for one expression.
type evalAnswer struct {
	result  string
	html    string
	err     error
	expires time.Time
}

// eval answers expr in pkgPath, reusing an answer younger than evalCacheTTL
// and sharing one node query between the readers asking at the same time.
// The queries run detached from the reader who started them, each under its
// own deadline, so a closed tab does not fail the readers waiting on them.
func (h *Handler) eval(ctx context.Context, key, pkgPath, expr string, tree bool) evalAnswer {
	if a, ok := h.cachedEval(key); ok {
		return a
	}

	ch := h.evalGroup.DoChan(key, func() (v any, _ error) {
		// DoChan runs this on a goroutine of its own, where a panic would
		// stop gnoweb: it is an answer the node could not give instead.
		defer func() {
			if p := recover(); p != nil {
				h.deps.Logger.Error("playground eval panicked", "pkg_path", pkgPath, "panic", p)
				v = evalAnswer{err: fmt.Errorf("%w: eval panicked", ErrEvalUnavailable)}
			}
		}()
		select {
		case h.evalsInFlight <- struct{}{}:
			defer func() { <-h.evalsInFlight }()
		default:
			return evalAnswer{err: fmt.Errorf("%w: too many evaluations in flight", ErrEvalUnavailable)}, nil
		}
		a := h.query(context.WithoutCancel(ctx), pkgPath, expr, tree)
		a.expires = time.Now().Add(evalCacheTTL)
		// Only the chain's answer is kept: a node that could not answer
		// may answer the next reader.
		if !errors.Is(a.err, ErrEvalUnavailable) && !errors.Is(a.err, ErrEvalTimeout) {
			h.evals.Add(key, a)
		}
		return a, nil
	})

	select {
	case res := <-ch:
		return res.Val.(evalAnswer)
	case <-ctx.Done():
		return evalAnswer{err: fmt.Errorf("%w: %w", ErrEvalTimeout, ctx.Err())}
	}
}

// query asks the node for expr in pkgPath, as a tree if asked and the node
// sends it and it renders within maxEvalTreeBytes, else as text. Each node
// query gets Deps.Timeout: the text one does not run on what the tree's left,
// so its answer reaches the cache even when its reader timed out.
func (h *Handler) query(ctx context.Context, pkgPath, expr string, tree bool) evalAnswer {
	if tree {
		qctx, cancel := context.WithTimeout(ctx, h.deps.Timeout)
		res, err := h.deps.Client.EvalJSON(qctx, pkgPath, expr)
		cancel()
		if err == nil {
			var html string
			if html, err = state.EvalTree(res, "/"+pkgPath, maxEvalResultBytes, maxEvalTreeBytes); err == nil {
				return evalAnswer{html: html}
			}
		} else if !errors.Is(err, ErrEvalTooLarge) && !errors.Is(err, ErrEvalUnknownQuery) {
			return evalAnswer{err: err}
		}
		h.deps.Logger.Debug("playground eval tree not shown", "pkg_path", pkgPath, "error", err)
	}
	qctx, cancel := context.WithTimeout(ctx, h.deps.Timeout)
	defer cancel()
	res, err := h.deps.Client.Eval(qctx, pkgPath, expr)
	return evalAnswer{result: capEvalResult(res), err: err}
}

// evalKey is the cache key of expr in pkgPath, answered in format. The length
// prefix keeps two different pairs from sharing a key.
func evalKey(format, pkgPath, expr string) string {
	return fmt.Sprintf("%s:%d:%s%s", format, len(pkgPath), pkgPath, expr)
}

// cachedEval is the answer for key younger than evalCacheTTL, if any.
func (h *Handler) cachedEval(key string) (evalAnswer, bool) {
	a, ok := h.evals.Get(key)
	return a, ok && time.Now().Before(a.expires)
}

// capEvalResult cuts a result longer than maxEvalResultBytes and says how
// much was cut, inside the quotes of a ("…" string) result for Preview to read.
func capEvalResult(b []byte) string {
	if len(b) <= maxEvalResultBytes {
		return string(b)
	}
	if n := quotedCut(string(b)); n > 0 {
		return fmt.Sprintf(`%s\n`+evalCutMarker+`" string)`, b[:n], n, len(b))
	}
	n := maxEvalResultBytes
	for n > 0 && !utf8.RuneStart(b[n]) {
		n--
	}
	return fmt.Sprintf("%s\n"+evalCutMarker, b[:n], n, len(b))
}

// quotedCut is where to cut a long ("…" string) result so no escape of the
// Go literal is split, or 0 for any other result.
func quotedCut(s string) int {
	rest, ok := strings.CutPrefix(s, `("`)
	if !ok || !strings.HasSuffix(s, `" string)`) {
		return 0
	}
	for {
		_, _, tail, err := strconv.UnquoteChar(rest, '"')
		if err != nil {
			return 0 // the literal ends early: the result is several values
		}
		if len(s)-len(tail) > maxEvalResultBytes-len(`" string)`) {
			return len(s) - len(rest)
		}
		rest = tail
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
