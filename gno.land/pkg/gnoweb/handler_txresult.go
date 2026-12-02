package gnoweb

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb/feature/state"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/indexer"
	"github.com/gnolang/gno/tm2/pkg/crypto"
)

// txResultIndexer is the subset of *indexer.Client the tx-result endpoint
// consumes.
type txResultIndexer interface {
	LatestBlockHeight(ctx context.Context) (int, error)
	CallAfter(ctx context.Context, caller, pkgPath, fn string, after int) (*indexer.Result, error)
	ResultByHash(ctx context.Context, hash string) (*indexer.Result, error)
}

const (
	// txResultSlots caps the indexer queries the endpoint runs at once,
	// below the indexer client's 16: a crowd watching the same call must not
	// queue ahead of search. A request that finds none free is told to try again,
	// which a watch does anyway.
	txResultSlots = 4

	// txResultTimeout bounds a request: a watch asks again, and a reader
	// waiting on a start height must not wait on the node's own timeout.
	txResultTimeout = 5 * time.Second

	maxTxResultBody  = 1 << 10
	maxTxResultError = 512
)

// txResultRequest is the body of POST /_/api/tx-result. Caller, Path, Func
// and After name caller's first call to Path's Func above block After. Hash
// names a transaction, which must call Path's Func. A body naming neither
// asks for the chain's height, which a watch starts from: the reader has not
// sent anything yet, so their transaction lands above it.
type txResultRequest struct {
	Caller string `json:"caller"`
	Path   string `json:"path"`
	Func   string `json:"func"`
	After  int    `json:"after"`
	Hash   string `json:"hash"`
}

// txResultResponse carries Height, or Tx once the transaction is in the
// indexer, or nothing while it is not.
type txResultResponse struct {
	Height int64         `json:"height,omitempty"`
	Tx     *txResultJSON `json:"tx,omitempty"`
}

type txResultJSON struct {
	Hash    string `json:"hash"`
	Height  int    `json:"height"`
	Success bool   `json:"success"`
	GasUsed int    `json:"gas_used"`
	Fee     string `json:"fee"`
	Error   string `json:"error,omitempty"`
}

// handlerTxResult answers POST /_/api/tx-result, which a $help call card asks
// once the reader has copied its command or clicked Execute, to show what
// became of the transaction. It reads the chain, not the wallet, so any
// signer works.
func handlerTxResult(client ClientAdapter, idx txResultIndexer, limiter *state.IPLimiter, logger *slog.Logger) http.Handler {
	slots := make(chan struct{}, txResultSlots)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSONErrorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		// As on /_/api/eval: a JSON body makes a cross-site fetch need a
		// preflight gnoweb never approves, and keeps the reader's address
		// out of URLs and access logs.
		if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
			writeJSONErrorResponse(w, http.StatusUnsupportedMediaType, "the body must be application/json")
			return
		}
		switch r.Header.Get("Sec-Fetch-Site") {
		case "", "same-origin", "none":
		default:
			writeJSONErrorResponse(w, http.StatusForbidden, "cross-origin request refused")
			return
		}
		if !limiter.AllowRequest(r) {
			writeJSONErrorResponse(w, http.StatusTooManyRequests, "rate limit exceeded, please slow down")
			return
		}

		var req txResultRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTxResultBody)).Decode(&req); err != nil {
			writeJSONErrorResponse(w, http.StatusBadRequest, "invalid request body")
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), txResultTimeout)
		defer cancel()
		// A reader who stopped the watch or left says nothing about the node
		// or the indexer.
		gone := func() bool { return r.Context().Err() != nil }

		if req.Caller == "" && req.Hash == "" {
			// The higher of gnoweb's node and the indexer: the reader's wallet
			// may broadcast through a node ahead of gnoweb's, and both are
			// below the block their call will land in.
			height, err := client.LatestHeight(ctx)
			if tip, terr := idx.LatestBlockHeight(ctx); terr == nil {
				height, err = max(height, int64(tip)), nil
			}
			switch {
			case gone():
			case err != nil:
				logger.Warn("tx-result: chain height unavailable", "error", err)
				writeJSONErrorResponse(w, http.StatusBadGateway, "the chain height is unavailable")
			default:
				writeJSON(w, http.StatusOK, txResultResponse{Height: height})
			}
			return
		}

		if bad := req.problem(); bad != "" {
			writeJSONErrorResponse(w, http.StatusBadRequest, bad)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			writeJSONErrorResponse(w, http.StatusServiceUnavailable, "busy, try again")
			return
		}

		var res *indexer.Result
		var err error
		if req.Hash != "" {
			res, err = idx.ResultByHash(ctx, req.Hash)
			if err == nil && !res.Calls("", req.Path, req.Func) {
				writeJSONErrorResponse(w, http.StatusUnprocessableEntity, "This transaction does not call "+req.Func+".")
				return
			}
		} else {
			// A watch kept open for long looks in the indexer's last window:
			// a later start can only miss a call, never show an earlier one.
			after := req.After
			if tip, terr := idx.LatestBlockHeight(ctx); terr == nil {
				after = max(after, tip-indexer.CallWindow)
			}
			res, err = idx.CallAfter(ctx, req.Caller, req.Path, req.Func, after)
		}
		switch {
		case errors.Is(err, indexer.ErrNotFound):
			writeJSON(w, http.StatusOK, txResultResponse{})
		case gone():
		case err != nil:
			logger.Warn("tx-result: indexer query failed", "error", err)
			writeJSONErrorResponse(w, http.StatusBadGateway, "the indexer is unavailable")
		default:
			tx := &txResultJSON{
				Hash:    res.Hash,
				Height:  res.Height,
				Success: res.Success,
				GasUsed: res.GasUsed,
				Fee:     gasFee(res.GasFee.Amount, res.GasFee.Denom),
			}
			if !res.Success {
				tx.Error = truncateUTF8(res.Reason(), maxTxResultError)
			}
			writeJSON(w, http.StatusOK, txResultResponse{Tx: tx})
		}
	})
}

// problem says what is wrong with a request naming a call or a hash, before
// the indexer is asked about it.
func (req txResultRequest) problem() string {
	switch {
	case req.Path == "" || req.Func == "":
		return "path and func are required"
	case req.Hash != "":
		// A tm2 transaction hash is a SHA-256, printed by gnokey in base64.
		if b, err := base64.StdEncoding.DecodeString(req.Hash); err != nil || len(b) != 32 {
			return "hash must be a base64 transaction hash"
		}
	default:
		if _, err := crypto.AddressFromBech32(req.Caller); err != nil {
			return "caller must be an address"
		}
		if req.After < 0 {
			return "after must be a block height"
		}
	}
	return ""
}

// gasFee shows a fee in ugnot as GNOT: 122971ugnot is "0.122971 GNOT".
func gasFee(amount int64, denom string) string {
	if denom != "ugnot" {
		return strconv.FormatInt(amount, 10) + denom
	}
	return strconv.FormatFloat(float64(amount)/1e6, 'f', -1, 64) + " GNOT"
}

// truncateUTF8 cuts s to n bytes without splitting a rune, and marks the cut.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}
