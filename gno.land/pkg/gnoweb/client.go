package gnoweb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	gopath "path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	"github.com/gnolang/gno/gnovm/pkg/doc"
	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/bft/rpc/client"
	rpchttp "github.com/gnolang/gno/tm2/pkg/bft/rpc/lib/client/http"
	"github.com/gnolang/gno/tm2/pkg/std"
	"golang.org/x/sync/singleflight"
)

var (
	ErrClientPackageNotFound   = errors.New("package not found")
	ErrClientFileNotFound      = errors.New("file not found")
	ErrClientObjectNotFound    = errors.New("object not found")
	ErrClientRenderNotDeclared = errors.New("render function not declared")
	ErrClientBadRequest        = errors.New("bad request")
	ErrClientTimeout           = errors.New("RPC node request timeout")
	ErrClientUnknownQuery      = errors.New("RPC node has no such query")
	ErrClientResponse          = errors.New("RPC node response error")
	ErrClientResponseTooLarge  = errors.New("RPC node response too large")
)

// maxRPCResponseSize caps the data of every query answer. gnoweb sends only vm
// queries, and a node at v1.8.0 or later refuses a vm answer past
// vm.MaxQueryOutputBytes, so the cap refuses nothing a current node sends.
const maxRPCResponseSize = vm.MaxQueryOutputBytes

// maxRPCResponseBodySize bounds the bytes read for one RPC response: the base64
// of maxRPCResponseSize plus 1 MiB of JSON. Decoding can allocate far more.
const maxRPCResponseBodySize = (maxRPCResponseSize+2)/3*4 + 1<<20

// newNodeClient returns the RPC client gnoweb queries the node with.
func newNodeClient(remote string, timeout time.Duration) (*client.RPCClient, error) {
	caller, err := rpchttp.NewClient(remote, rpchttp.WithMaxResponseBytes(maxRPCResponseBodySize))
	if err != nil {
		return nil, err
	}
	return client.NewRPCClient(caller, client.WithRequestTimeout(timeout)), nil
}

// defaultMaxConcurrentRPC caps in-flight outbound RPCs per rpcClient
// when AppConfig.MaxConcurrentRPC is left at zero. Under the lazy-
// preview model, one viewport can fire dozens of fragment requests in
// parallel; without this gate they would saturate the chain node. 32
// keeps chain-side load tight while still absorbing a typical viewport
// burst — queueing past that is preferable to fanning out unbounded
// work to the node. Operators can tune via AppConfig when the chain
// node has more headroom (or less).
const defaultMaxConcurrentRPC = 32

// acquireRPCSlot blocks until a slot is free or ctx is cancelled, then
// returns a release function that frees the slot. Always returns a
// non-nil release fn so callers can defer unconditionally.
func acquireRPCSlot(ctx context.Context, slots chan struct{}) (func(), error) {
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	case <-ctx.Done():
		return func() {}, ctx.Err()
	}
}

// checkResponseSize enforces maxRPCResponseSize on a raw qres.Data slice.
// The wrapped error preserves errors.Is matching against the sentinel
// while exposing the size in logs for forensics.
func checkResponseSize(data []byte) error {
	if len(data) > maxRPCResponseSize {
		return fmt.Errorf("%w: %d bytes (max %d)", ErrClientResponseTooLarge, len(data), maxRPCResponseSize)
	}
	return nil
}

type FileMeta struct {
	Lines  int
	SizeKB float64
}

type ClientAdapter interface {
	// Realm fetch the content of a realm from a given path and
	// return the data.
	Realm(ctx context.Context, path, args string) ([]byte, error) // raw Render() bytes

	// File fetches the source file from a given package path and
	// filename. `height = 0` queries the latest block; positive values
	// pin the query to that historical height.
	File(ctx context.Context, path, filename string, height int64) ([]byte, FileMeta, error)

	// ListFiles lists all source files available in a specified
	// package path. `height = 0` queries the latest block; non-zero
	// pins the listing to a historical block.
	ListFiles(ctx context.Context, path string, height int64) ([]string, error)

	// QueryPath list any path given the specified prefix
	ListPaths(ctx context.Context, prefix string, limit int) ([]string, error)

	// Doc retrieves the JSON doc suitable for printing from a
	// specified package path. `height = 0` queries the latest block;
	// any positive value pins the query to that historical height.
	Doc(ctx context.Context, path string, height int64) (*doc.JSONDocumentation, error)

	// StatePkg retrieves the root state tree for a package. `height
	// = 0` queries the latest block; positive values are forwarded
	// to ABCI as-is.
	StatePkg(ctx context.Context, path string, height int64) ([]byte, error)

	// StateObject retrieves the children of an object by ObjectID at
	// the given block height (0 for latest).
	StateObject(ctx context.Context, oid string, height int64) ([]byte, error)

	// StateType retrieves a type definition by TypeID at the given
	// block height (0 for latest).
	StateType(ctx context.Context, typeId string, height int64) ([]byte, error)

	// PackageMeta reports whether a path holds a live package, one parked
	// awaiting an approver, or nothing. An absent path is a nil error with
	// status "absent", not ErrClientPackageNotFound: the caller needs to tell
	// "nothing here" from "the node did not answer".
	PackageMeta(ctx context.Context, path string) (*vm.PackageMeta, error)

	// Eval evaluates a read-only Gno expression (`vm/qeval`) and returns the
	// raw result, one line per return value. pkgPath carries no domain, since
	// the client adds its own, and no dot: the node splits pkgPath from expr on
	// the first dot after the first slash. expr is the caller's to keep safe.
	// It is for gnoweb's own expressions, and queries like any page.
	Eval(ctx context.Context, pkgPath, expr string) ([]byte, error)

	// GasPrice returns the chain's current gas price (`auth/gasprice`),
	// which the chain adjusts every block.
	GasPrice(ctx context.Context) (std.GasPrice, error)

	// PublicEval is Eval for an expression a reader wrote (/_/api/eval): it
	// queries within its own, smaller pool, so readers' evals cannot starve
	// the pages, and its failures log at Debug, without the expression.
	PublicEval(ctx context.Context, pkgPath, expr string) ([]byte, error)
}

type rpcClient struct {
	domain   string
	logger   *slog.Logger
	client   *client.RPCClient
	rpcSlots chan struct{}

	// gasMu guards the cached gas price; it is never held across the query.
	gasMu    sync.Mutex
	gasPrice std.GasPrice
	gasRead  time.Time // last successful query, zero before the first
	gasAt    time.Time // last query, failed or not
	// gasQuery runs one query at a time, which callers with no usable
	// price wait for and the others leave to refresh in the background.
	gasQuery singleflight.Group

	// evalSlots caps PublicEval's queries among rpcSlots' at a quarter: a
	// public eval takes one of each, so it counts against the cap like any
	// query, and a burst of them, whose expressions are readers', leaves
	// most slots to the pages.
	evalSlots chan struct{}
}

// gasPriceTTL is how long a gas price is served before it is refreshed. The
// price moves per block and the fee carries a margin, so a stale one is fine.
const gasPriceTTL = 30 * time.Second

// gasPriceMaxAge is how old a price may be and still be served as the
// chain's; past it, failed refreshes leave no price, and the page says the
// fee is estimated.
const gasPriceMaxAge = 3 * gasPriceTTL

// gasPriceTimeout bounds the query.
const gasPriceTimeout = 2 * time.Second

var _ ClientAdapter = (*rpcClient)(nil)

// NewRPCClientAdapter creates a new instance of rpcClient.
// maxConcurrentRPC ≤ 0 ⇒ defaultMaxConcurrentRPC; positive values cap
// in-flight outbound RPCs at that count.
func NewRPCClientAdapter(logger *slog.Logger, cli *client.RPCClient, domain string, maxConcurrentRPC int) ClientAdapter {
	if maxConcurrentRPC <= 0 {
		maxConcurrentRPC = defaultMaxConcurrentRPC
	}
	return &rpcClient{
		logger:    logger,
		domain:    domain,
		client:    cli,
		rpcSlots:  make(chan struct{}, maxConcurrentRPC),
		evalSlots: make(chan struct{}, max(1, maxConcurrentRPC/4)),
	}
}

// RenderRealm renders the content of a realm from a given path
// and arguments into the provided writer. It uses Goldmark for
// Markdown processing to generate HTML content.
func (c *rpcClient) Realm(ctx context.Context, path, args string) ([]byte, error) {
	const qpath = "vm/qrender"

	path = strings.Trim(path, "/")
	data := fmt.Sprintf("%s/%s:%s", c.domain, path, args)

	return c.query(ctx, qpath, []byte(data), 0)
}

// Eval evaluates expr inside pkgPath through vm/qeval.
func (c *rpcClient) Eval(ctx context.Context, pkgPath, expr string) ([]byte, error) {
	return c.query(ctx, "vm/qeval", c.evalData(pkgPath, expr), 0)
}

// PublicEval evaluates a reader's expr inside pkgPath through vm/qeval.
func (c *rpcClient) PublicEval(ctx context.Context, pkgPath, expr string) ([]byte, error) {
	return c.queryWith(ctx, "vm/qeval", c.evalData(pkgPath, expr), 0, true)
}

func (c *rpcClient) evalData(pkgPath, expr string) []byte {
	return fmt.Appendf(nil, "%s/%s.%s", c.domain, strings.Trim(pkgPath, "/"), expr)
}

// GasPrice answers the last price read from auth/gasprice. Once one exists
// it is returned at once, and a stale one is refreshed in the background;
// a read waits, bounded by gasPriceTimeout, only while none is usable: none
// read yet, or the last one older than gasPriceMaxAge. A failed query keeps
// the last price and is retried after gasPriceTTL.
func (c *rpcClient) GasPrice(ctx context.Context) (std.GasPrice, error) {
	c.gasMu.Lock()
	gp, read, at := c.gasPrice, c.gasRead, c.gasAt
	c.gasMu.Unlock()

	usable := !read.IsZero() && time.Since(read) < gasPriceMaxAge
	stale := time.Since(at) >= gasPriceTTL
	if !usable && stale {
		// No usable price: every caller waits for the one read, rather
		// than getting none while the node is answering.
		ch := c.gasQuery.DoChan("", func() (any, error) { return c.queryGasPrice(ctx) })
		select {
		case res := <-ch:
			if res.Err != nil {
				return std.GasPrice{}, res.Err
			}
			return res.Val.(std.GasPrice), nil
		case <-ctx.Done():
			return std.GasPrice{}, ctx.Err()
		}
	}
	if stale {
		c.gasQuery.DoChan("", func() (any, error) { return c.queryGasPrice(ctx) })
	}
	if !usable {
		return std.GasPrice{}, errors.New("gas price unavailable")
	}
	return gp, nil
}

// queryGasPrice reads auth/gasprice and caches it. The query is detached from
// the caller's cancellation: its answer is shared, and a refresh outlives
// the request that started it.
func (c *rpcClient) queryGasPrice(ctx context.Context) (std.GasPrice, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gasPriceTimeout)
	defer cancel()
	var gp std.GasPrice
	res, err := c.query(ctx, "auth/gasprice", nil, 0)
	if err == nil {
		err = amino.UnmarshalJSON(res, &gp)
	}

	c.gasMu.Lock()
	defer c.gasMu.Unlock()
	c.gasAt = time.Now()
	if err != nil {
		c.logger.Warn("gas price unavailable", "error", err)
		return std.GasPrice{}, fmt.Errorf("unable to query gas price: %w", err)
	}
	c.gasPrice, c.gasRead = gp, c.gasAt
	return gp, nil
}

// validFileName reports whether vm/qfile reads name as a file of the package
// itself. vm/qfile splits paths with std.SplitFilepath, where a separator, a
// dot segment or a name without a dot resolves to another path.
func validFileName(name string) bool {
	_, file := std.SplitFilepath(gopath.Join("pkg", name))
	return file == name
}

// SourceFile fetches and writes the source file from a given
// package path and file name to the provided writer. It uses
// Chroma for syntax highlighting or Raw style source.
func (c *rpcClient) File(ctx context.Context, path, fileName string, height int64) (out []byte, meta FileMeta, err error) {
	const qpath = "vm/qfile"

	fileName = strings.TrimSpace(fileName)
	if fileName == "" || !validFileName(fileName) {
		return nil, meta, ErrClientFileNotFound
	}

	// XXX: Consider moving this into gnoclient
	fullPath := gopath.Join(c.domain, strings.Trim(path, "/"), fileName)

	source, err := c.query(ctx, qpath, []byte(fullPath), height)
	if err != nil {
		// XXX: this is a bit ugly, we should make the keeper return an
		// assertable error.
		if strings.Contains(err.Error(), "not available") {
			return nil, meta, ErrClientPackageNotFound
		}

		return nil, meta, err
	}

	meta = FileMeta{
		Lines:  strings.Count(string(source), "\n"),
		SizeKB: float64(len(source)) / 1024.0,
	}

	// Use raw syntax for source
	return source, meta, nil
}

// ListFiles lists all source files available in a specified
// package path by querying the RPC client.
func (c *rpcClient) ListFiles(ctx context.Context, path string, height int64) ([]string, error) {
	const qpath = "vm/qfile"

	// XXX: Consider moving this into gnoclient
	pkgPath := strings.Trim(path, "/")
	fullPath := fmt.Sprintf("%s/%s", c.domain, pkgPath)
	res, err := c.query(ctx, qpath, []byte(fullPath), height)
	if err != nil {
		return nil, err
	}

	files := strings.Split(strings.TrimSpace(string(res)), "\n")
	return files, nil
}

// Sources lists all source files available in a specified
// package path by querying the RPC client.
func (c *rpcClient) ListPaths(ctx context.Context, prefix string, limit int) ([]string, error) {
	qpath := "vm/qpaths"
	// The node reads the cap off the query string and silently applies its
	// own default (1000) when none is given. Not forwarding it meant `limit`
	// was a dead parameter and every caller saw the lexicographically first
	// 1000 paths, with nothing to say the rest existed.
	if limit > 0 {
		qpath += "?limit=" + strconv.Itoa(limit)
	}

	// XXX: Consider moving this into gnoclient
	res, err := c.query(ctx, qpath, []byte(prefix), 0)
	if err != nil {
		return nil, err
	}

	// update the paths to be relative to the root instead of the domain
	paths := strings.Split(strings.TrimSpace(string(res)), "\n")
	for i, path := range paths {
		paths[i] = strings.TrimPrefix(path, c.domain)
	}

	return paths, nil
}

// Doc retrieves the JSON doc suitable for printing from a
// specified package path. `height = 0` queries the latest block.
func (c *rpcClient) Doc(ctx context.Context, pkgPath string, height int64) (*doc.JSONDocumentation, error) {
	const qpath = "vm/qdoc"

	args := fmt.Sprintf("%s/%s", c.domain, strings.Trim(pkgPath, "/"))
	res, err := c.query(ctx, qpath, []byte(args), height)
	if err != nil {
		return nil, fmt.Errorf("unable to query qdoc for %s: %w", pkgPath, err)
	}

	jdoc := &doc.JSONDocumentation{}
	if err := amino.UnmarshalJSON(res, jdoc); err != nil {
		c.logger.Warn("unable to unmarshal qdoc, client is probably outdated")
		return nil, fmt.Errorf("unable to unmarshal qdoc for %s: %w", pkgPath, err)
	}

	return jdoc, nil
}

// StatePkg retrieves root state tree for a package via vm/qpkg_json.
// `height = 0` queries the latest block.
func (c *rpcClient) StatePkg(ctx context.Context, path string, height int64) ([]byte, error) {
	const qpath = "vm/qpkg_json"

	path = strings.Trim(path, "/")
	data := fmt.Sprintf("%s/%s", c.domain, path)
	return c.query(ctx, qpath, []byte(data), height)
}

// PackageMeta queries vm/qpkgmeta_json. Always at the latest height: the
// question is whether the package is live *now*, and a historical answer would
// say nothing about whether it still needs approving.
func (c *rpcClient) PackageMeta(ctx context.Context, path string) (*vm.PackageMeta, error) {
	const qpath = "vm/qpkgmeta_json"

	path = strings.Trim(path, "/")
	data := fmt.Sprintf("%s/%s", c.domain, path)
	raw, err := c.query(ctx, qpath, []byte(data), 0)
	if err != nil {
		return nil, err
	}
	var meta vm.PackageMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, fmt.Errorf("unable to decode package meta: %w", err)
	}
	return &meta, nil
}

// StateObject retrieves an object by ObjectID via vm/qobject_json
// at the given block height (0 for latest).
func (c *rpcClient) StateObject(ctx context.Context, oid string, height int64) ([]byte, error) {
	const qpath = "vm/qobject_json"

	return c.query(ctx, qpath, []byte(oid), height)
}

// StateType retrieves a type definition by TypeID via vm/qtype_json
// at the given block height (0 for latest).
func (c *rpcClient) StateType(ctx context.Context, typeId string, height int64) ([]byte, error) {
	const qpath = "vm/qtype_json"

	return c.query(ctx, qpath, []byte(typeId), height)
}

// query sends a query to the RPC client and returns the response
// data. `height = 0` uses the latest block; any positive value pins
// the query to that historical height via ABCIQueryWithOptions.
func (c *rpcClient) query(ctx context.Context, qpath string, data []byte, height int64) ([]byte, error) {
	return c.queryWith(ctx, qpath, data, height, false)
}

// queryWith is query; public marks data as an expression a reader wrote (see
// PublicEval): its failures are that reader's input, not the node's, and
// the expression stays out of the logs above Debug.
func (c *rpcClient) queryWith(ctx context.Context, qpath string, data []byte, height int64, public bool) ([]byte, error) {
	// Debug, not Info: `data` carries caller-supplied OID/TID/file —
	// at hot-path rates this would amplify log volume by an order of
	// magnitude. Failures still log at Warn/Error below.
	c.logger.Debug("querying node", "path", qpath, "data", string(data), "height", height)

	// Bound concurrent outbound RPCs process-wide so gnoweb cannot
	// hammer the chain node under HTTP burst — orthogonal to any
	// HTTP-level rate limit (gnoweb's or nginx's), which sees neither
	// the fan-out nor the per-request RPC count. A public eval first takes
	// one of its own, fewer, slots, then a shared one.
	pools := []chan struct{}{c.rpcSlots}
	if public {
		pools = []chan struct{}{c.evalSlots, c.rpcSlots}
	}
	for _, slots := range pools {
		release, err := acquireRPCSlot(ctx, slots)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return nil, ErrClientTimeout
			}
			return nil, err
		}
		defer release()
	}

	start := time.Now()
	opts := client.DefaultABCIQueryOptions
	if height > 0 {
		opts.Height = height
	}
	qres, err := c.client.ABCIQueryWithOptions(ctx, qpath, data, opts)
	took := time.Since(start)
	if err != nil {
		// Unexpected error from the RPC client itself
		attrs := []any{"path", qpath, "error", err, "took", took}
		if !public {
			attrs = append(attrs, "data", string(data))
		}
		c.logger.Error("query request failed", attrs...)

		if errors.Is(err, context.DeadlineExceeded) {
			// Don't leak transport URL / endpoint detail into the wrapped
			// error — the typed sentinel + qpath via logger is enough.
			return nil, ErrClientTimeout
		}
		if errors.Is(err, rpchttp.ErrResponseTooLarge) {
			return nil, ErrClientResponseTooLarge
		}

		return nil, fmt.Errorf("%w: %s", ErrClientBadRequest, err.Error())
	}

	// Log the response at debug level for detailed tracing
	c.logger.Debug("query response received",
		"path", qpath,
		"data", string(data),
		"response_error", qres.Response.Error,
		"took", took,
	)

	qerr := qres.Response.Error
	if qerr == nil {
		if sizeErr := checkResponseSize(qres.Response.Data); sizeErr != nil {
			c.logger.Error("RPC response exceeded size cap",
				"path", qpath, "size", len(qres.Response.Data))
			return nil, sizeErr
		}
		return qres.Response.Data, nil
	}

	msg, level, mapped := classifyQueryError(qerr)
	if public {
		c.logger.Debug("eval failed", "error", qerr)
	} else {
		c.logger.Log(ctx, level, msg, "path", qpath, "data", string(data), "error", qerr)
	}
	return nil, mapped
}

// classifyQueryError maps a node error to the message and level it is
// logged at, and the client error callers test for.
func classifyQueryError(qerr error) (string, slog.Level, error) {
	switch {
	case errors.Is(qerr, vm.InvalidPkgPathError{}), errors.Is(qerr, vm.InvalidPackageError{}):
		return "package not found", slog.LevelWarn, ErrClientPackageNotFound
	case errors.Is(qerr, vm.InvalidFileError{}):
		return "file not found", slog.LevelWarn, ErrClientFileNotFound
	case errors.Is(qerr, vm.ObjectNotFoundError{}):
		return "object not found", slog.LevelWarn, ErrClientObjectNotFound
	case errors.Is(qerr, vm.InvalidExprError{}):
		// vm/qtype_json returns InvalidExprError("type not found: …") when
		// the TypeID is unknown. Map to the same not-found sentinel so the
		// state explorer renders a 404 (the type page is gone) instead of
		// the generic 500.
		return "type not found", slog.LevelWarn, ErrClientObjectNotFound
	case errors.Is(qerr, vm.NoRenderDeclError{}):
		return "render function not declared", slog.LevelWarn, ErrClientRenderNotDeclared
	case errors.Is(qerr, vm.ExportSizeExceededError{}):
		// The node refused the query because its response is too large. That
		// is the same condition gnoweb's own maxRPCResponseSize cap reports, so
		// route it to the same sentinel (state.mapClientError renders it as 502,
		// not a generic 500).
		return "node refused oversized response", slog.LevelWarn,
			fmt.Errorf("%w: rejected by node export size guard", ErrClientResponseTooLarge)
	case errors.Is(qerr, vm.ExportDepthExceededError{}):
		// Sibling of the size guard above: the node refused a response nested
		// past maxExportDepth. Route it to the same sentinel so it renders as a
		// 502 rather than a generic 500 — from the client's side it is the same
		// "the node would not serialize this" condition.
		//
		// Defensive, not expected: the value-returning endpoints gnoweb calls
		// (qpkg_json / qobject_json) resolve persisted data, whose children
		// collapse to RefValue one level in, so they do not reach the depth cap
		// (measured: a 600-node persisted list exports to 899 bytes). Mapped
		// anyway so a future endpoint — or a shape that does not collapse —
		// cannot regress this into a generic 500.
		return "node refused deeply nested response", slog.LevelWarn,
			fmt.Errorf("%w: rejected by node export depth guard", ErrClientResponseTooLarge)
	case errors.Is(qerr, std.QueryTimeoutError{}):
		// The node stopped the query at its wall-clock timeout.
		return "node query timeout", slog.LevelWarn, ErrClientTimeout
	case errors.Is(qerr, std.UnknownRequestError{}):
		// An older node, without an endpoint gnoweb can do without: Debug,
		// or every card read on that node would log an error.
		return "node has no such query", slog.LevelDebug, fmt.Errorf("%w: %w", ErrClientUnknownQuery, qerr)
	default:
		// fallback on general error
		return "node response error", slog.LevelError, fmt.Errorf("%w: %w", ErrClientResponse, qerr)
	}
}
