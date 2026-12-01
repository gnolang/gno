package rpcserver

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	goerrors "errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gnolang/gno/tm2/pkg/telemetry"
	"github.com/gnolang/gno/tm2/pkg/telemetry/metrics"
	"github.com/gnolang/gno/tm2/pkg/telemetry/traces"
	"github.com/gorilla/websocket"

	"github.com/gnolang/gno/tm2/pkg/amino"
	types "github.com/gnolang/gno/tm2/pkg/bft/rpc/lib/types"
	"github.com/gnolang/gno/tm2/pkg/errors"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/service"
)

// RegisterRPCFuncs adds a route for each function in the funcMap, as well as general jsonrpc and websocket handlers for all functions.
// "result" is the interface on which the result objects are registered, and is populated with every RPCResponse
// A JSON-RPC batch of more than maxBatchRequests requests is refused whole; 0 admits any batch.
func RegisterRPCFuncs(mux *http.ServeMux, funcMap map[string]*RPCFunc, logger *slog.Logger, maxBatchRequests int) {
	jsonRPCHandler := handleInvalidJSONRPCPaths(makeJSONRPCHandler(funcMap, logger, maxBatchRequests))

	// Check if metrics are enabled
	if telemetry.MetricsEnabled() {
		// HTTP endpoints
		for funcName, rpcFunc := range funcMap {
			mux.HandleFunc(
				"/"+funcName,
				telemetryMiddleware(
					makeHTTPHandler(rpcFunc, logger),
				),
			)
		}

		// JSONRPC endpoints
		mux.HandleFunc("/", telemetryMiddleware(jsonRPCHandler))

		return
	}

	// HTTP endpoints
	for funcName, rpcFunc := range funcMap {
		mux.HandleFunc("/"+funcName, makeHTTPHandler(rpcFunc, logger))
	}

	// JSONRPC endpoints
	mux.HandleFunc("/", jsonRPCHandler)
}

// -------------------------------------
// function introspection

// RPCFunc contains the introspected type information for a function
type RPCFunc struct {
	f        reflect.Value  // underlying rpc function
	args     []reflect.Type // type of each function arg
	returns  []reflect.Type // type of each return arg
	argNames []string       // name of each argument
	ws       bool           // websocket only
}

// NewRPCFunc wraps a function for introspection.
// f is the function, args are comma separated argument names
func NewRPCFunc(f any, args string) *RPCFunc {
	return newRPCFunc(f, args, false)
}

// NewWSRPCFunc wraps a function for introspection and use in the websockets.
func NewWSRPCFunc(f any, args string) *RPCFunc {
	return newRPCFunc(f, args, true)
}

func newRPCFunc(f any, args string, ws bool) *RPCFunc {
	var argNames []string
	if args != "" {
		argNames = strings.Split(args, ",")
	}
	return &RPCFunc{
		f:        reflect.ValueOf(f),
		args:     funcArgTypes(f),
		returns:  funcReturnTypes(f),
		argNames: argNames,
		ws:       ws,
	}
}

// return a function's argument types
func funcArgTypes(f any) []reflect.Type {
	t := reflect.TypeOf(f)
	n := t.NumIn()
	typez := make([]reflect.Type, n)
	for i := range n {
		typez[i] = t.In(i)
	}
	return typez
}

// return a function's return types
func funcReturnTypes(f any) []reflect.Type {
	t := reflect.TypeOf(f)
	n := t.NumOut()
	typez := make([]reflect.Type, n)
	for i := range n {
		typez[i] = t.Out(i)
	}
	return typez
}

// function introspection
// -----------------------------------------------------------------------------
// rpc.json

// jsonrpc calls grab the given method's function info and runs reflect.Call
func makeJSONRPCHandler(funcMap map[string]*RPCFunc, logger *slog.Logger, maxBatchRequests int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, span := traces.Tracer().Start(r.Context(), traceMakeJSONRPCHandler)
		defer span.End()
		b, err := io.ReadAll(r.Body)
		if err != nil {
			if werr := WriteRPCResponseHTTP(w, types.RPCInvalidRequestError(types.JSONRPCStringID(""), errors.Wrap(err, "error reading request body"))); werr != nil {
				logger.Error("failed to write RPC response", "err", werr)
			}
			return
		}
		// if its an empty request (like from a browser),
		// just display a list of functions
		if len(b) == 0 {
			writeListOfEndpoints(w, funcMap)
			return
		}

		// net/http discards a HEAD body, so a batch's answers would reach nobody: it
		// gets the status and headers before its first call.
		if r.Method == http.MethodHead && bytes.HasPrefix(bytes.TrimSpace(b), []byte("[")) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			return
		}

		// --- Branch 1: Attempt to Unmarshal as a Batch (Slice) of raw messages ---
		var rawRequests []json.RawMessage
		if err := json.Unmarshal(b, &rawRequests); err == nil {
			if err := batchTooLarge(len(rawRequests), maxBatchRequests); err != nil {
				if werr := WriteRPCResponseHTTP(w, types.RPCInvalidRequestError(types.JSONRPCStringID(""), err)); werr != nil {
					logger.Error("failed to write RPC response", "err", werr)
				}
				return
			}
			// Each answer is written as its call returns, so memory follows
			// the largest answer rather than the batch's total.
			answers := batchWriter{w: w}
			w.Header().Set("Content-Type", "application/json")
			for _, raw := range rawRequests {
				resp := answerBatchRequest(r, raw, funcMap, logger)
				if resp == nil {
					continue
				}
				if werr := answers.write(*resp); werr != nil {
					logger.Error("failed to write RPC response", "err", werr)
					return
				}
				// Flushed, an answer meets a client that has hung up at once,
				// rather than once net/http's buffers fill.
				if werr := http.NewResponseController(w).Flush(); werr != nil {
					logger.Error("failed to write RPC response", "err", werr)
					return
				}
			}

			if answers.written {
				if werr := answers.close(); werr != nil {
					logger.Error("failed to write RPC response", "err", werr)
				}
				return
			}
		}

		// --- Branch 2: Attempt to Unmarshal as a Single Request ---
		var request types.RPCRequest
		if err := json.Unmarshal(b, &request); err == nil {
			resp, streamable := processRequest(r, request, funcMap, logger)
			if streamable != nil {
				if werr := WriteStreamingRPCResponseHTTP(r, w, request.ID, streamable); werr != nil {
					logger.Error("failed to write RPC response", "err", werr)
				}
				return
			}
			if resp != nil {
				if werr := WriteRPCResponseHTTP(w, *resp); werr != nil {
					logger.Error("failed to write RPC response", "err", werr)
				}
				return
			}
		} else {
			if werr := WriteRPCResponseHTTP(w, types.RPCParseError(types.JSONRPCStringID(""), errors.Wrap(err, "error unmarshalling request"))); werr != nil {
				logger.Error("failed to write RPC response", "err", werr)
			}
			return
		}
	}
}

// batchTooLarge returns the error refusing a batch of n requests, or nil when
// n is within limit. A limit of 0 admits any batch.
func batchTooLarge(n, limit int) error {
	if limit > 0 && n > limit {
		return fmt.Errorf("batch of %d requests exceeds the limit of %d", n, limit)
	}
	return nil
}

// answerBatchRequest returns the answer to one element of a batch, or nil for
// a notification.
func answerBatchRequest(r *http.Request, raw json.RawMessage, funcMap map[string]*RPCFunc, logger *slog.Logger) (resp *types.RPCResponse) {
	var req types.RPCRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		answer := types.RPCInvalidRequestError(types.JSONRPCStringID(""), errors.Wrap(err, "error unmarshalling request"))
		return &answer
	}
	defer recoverAnswer(logger, req.ID, &resp)
	resp, streamable := processRequest(r, req, funcMap, logger)
	if streamable != nil {
		// A streamed result writes its own compact envelope, which would
		// break the json.MarshalIndent bytes of the array, and the client
		// expects one entry per request, so the slot carries an error.
		answer := types.RPCInternalError(
			req.ID,
			errors.New("streaming results are not supported in batch JSON-RPC requests; send the method as a single request"),
		)
		return &answer
	}
	return resp
}

// recoverAnswer, deferred by the call answering one request of a batch, turns
// a panic into an internal error answer for that request, so the answers
// already written stay a valid array.
func recoverAnswer(logger *slog.Logger, id types.JSONRPCID, resp **types.RPCResponse) {
	if e := recover(); e != nil {
		logger.Error("Panic in JSON-RPC batch request", "err", e, "stack", string(debug.Stack()))
		answer := types.RPCInternalError(id, fmt.Errorf("%v", e))
		*resp = &answer
	}
}

// processRequest checks and processes a single JSON-RPC request. If the
// request returns a StreamableResult, it is returned via the second return
// value and the caller is expected to write the streaming envelope; in that
// case the *RPCResponse is nil. Otherwise the *RPCResponse is the response
// to write back, or nil for notifications and validation failures that
// produce no response.
func processRequest(r *http.Request, req types.RPCRequest, funcMap map[string]*RPCFunc, logger *slog.Logger) (*types.RPCResponse, types.StreamableResult) {
	_, span := traces.Tracer().Start(r.Context(), "processRequest")
	defer span.End()
	// Skip notifications (an empty ID indicates no response should be sent)
	if req.ID == types.JSONRPCStringID("") {
		logger.Debug("Skipping notification (empty ID)")
		return nil, nil
	}

	// Check that the URL path is valid (assume only "/" is acceptable)
	if len(r.URL.Path) > 1 {
		resp := types.RPCInvalidRequestError(req.ID, fmt.Errorf("invalid path: %s", r.URL.Path))
		return &resp, nil
	}

	// Look up the requested method in the function map.
	rpcFunc, ok := funcMap[req.Method]
	if !ok || rpcFunc.ws {
		resp := types.RPCMethodNotFoundError(req.ID)
		return &resp, nil
	}

	ctx := &types.Context{JSONReq: &req, HTTPReq: r}
	args := []reflect.Value{reflect.ValueOf(ctx)}
	if len(req.Params) > 0 {
		fnArgs, err := jsonParamsToArgs(rpcFunc, req.Params)
		if err != nil {
			resp := types.RPCInvalidParamsError(req.ID, errors.Wrap(err, "error converting json params to arguments"))
			return &resp, nil
		}
		args = append(args, fnArgs...)
	}

	// Call the RPC function using reflection.
	returns := rpcFunc.f.Call(args)
	logger.Debug("HTTPJSONRPC", "method", req.Method)

	// Convert the reflection return values into a result value for JSON serialization.
	result, err := unreflectResult(returns)
	if err != nil {
		resp := types.RPCInternalError(req.ID, err)
		return &resp, nil
	}

	if streamable, ok := result.(types.StreamableResult); ok {
		return nil, streamable
	}

	// Build and return a successful response.
	resp := types.NewRPCSuccessResponse(req.ID, result)
	return &resp, nil
}

func handleInvalidJSONRPCPaths(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Since the pattern "/" matches all paths not matched by other registered patterns we check whether the path is indeed
		// "/", otherwise return a 404 error
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}

		next(w, r)
	}
}

// telemetryMiddleware is the telemetry middleware handler
func telemetryMiddleware(next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		next.ServeHTTP(w, r)

		// Log the response time
		metrics.HTTPRequestTime.Record(
			context.Background(),
			time.Since(start).Milliseconds(),
		)
	}
}

func mapParamsToArgs(rpcFunc *RPCFunc, params map[string]json.RawMessage, argsOffset int) ([]reflect.Value, error) {
	values := make([]reflect.Value, len(rpcFunc.argNames))
	for i, argName := range rpcFunc.argNames {
		argType := rpcFunc.args[i+argsOffset]

		if p, ok := params[argName]; ok && p != nil && len(p) > 0 {
			val := reflect.New(argType)
			err := amino.UnmarshalJSON(p, val.Interface())
			if err != nil {
				return nil, err
			}
			values[i] = val.Elem()
		} else { // use default for that type
			values[i] = reflect.Zero(argType)
		}
	}

	return values, nil
}

func arrayParamsToArgs(rpcFunc *RPCFunc, params []json.RawMessage, argsOffset int) ([]reflect.Value, error) {
	if len(rpcFunc.argNames) != len(params) {
		return nil, errors.New("expected %v parameters (%v), got %v (%v)",
			len(rpcFunc.argNames), rpcFunc.argNames, len(params), params)
	}

	values := make([]reflect.Value, len(params))
	for i, p := range params {
		argType := rpcFunc.args[i+argsOffset]
		val := reflect.New(argType)
		err := amino.UnmarshalJSON(p, val.Interface())
		if err != nil {
			return nil, err
		}
		values[i] = val.Elem()
	}
	return values, nil
}

// raw is unparsed json (from json.RawMessage) encoding either a map or an
// array.
//
// Example:
//
//	rpcFunc.args = [rpctypes.Context string]
//	rpcFunc.argNames = ["arg"]
func jsonParamsToArgs(rpcFunc *RPCFunc, raw []byte) ([]reflect.Value, error) {
	const argsOffset = 1

	// TODO: Make more efficient, perhaps by checking the first character for '{' or '['?
	// First, try to get the map.
	var m map[string]json.RawMessage
	err := json.Unmarshal(raw, &m)
	if err == nil {
		return mapParamsToArgs(rpcFunc, m, argsOffset)
	}

	// Otherwise, try an array.
	var a []json.RawMessage
	err = json.Unmarshal(raw, &a)
	if err == nil {
		return arrayParamsToArgs(rpcFunc, a, argsOffset)
	}

	// Otherwise, bad format, we cannot parse
	return nil, errors.New("unknown type for JSON params: %v. Expected map or array", err)
}

// rpc.json
// -----------------------------------------------------------------------------
// rpc.http

// convert from a function name to the http handler
func makeHTTPHandler(rpcFunc *RPCFunc, logger *slog.Logger) http.HandlerFunc {
	// Exception for websocket endpoints
	if rpcFunc.ws {
		return func(w http.ResponseWriter, r *http.Request) {
			if werr := WriteRPCResponseHTTP(w, types.RPCMethodNotFoundError(types.JSONRPCStringID(""))); werr != nil {
				logger.Error("failed to write RPC response", "err", werr)
			}
		}
	}

	// All other endpoints
	return func(w http.ResponseWriter, r *http.Request) {
		if logger.Enabled(r.Context(), slog.LevelDebug) { // the clip allocates
			// The mux sends here only the exact path "/<name>" of a route.
			logger.Debug("HTTP HANDLER", "method", ClipForLog(r.Method), "path", r.URL.Path)
		}
		_, span := traces.Tracer().Start(r.Context(), traceMakeHTTPHandler)
		defer span.End()

		ctx := &types.Context{HTTPReq: r}
		args := []reflect.Value{reflect.ValueOf(ctx)}

		fnArgs, err := httpParamsToArgs(rpcFunc, r)
		if err != nil {
			if werr := WriteRPCResponseHTTP(w, types.RPCInvalidParamsError(types.JSONRPCStringID(""), errors.Wrap(err, "error converting http params to arguments"))); werr != nil {
				logger.Error("failed to write RPC response", "err", werr)
			}
			return
		}
		args = append(args, fnArgs...)

		returns := rpcFunc.f.Call(args)

		logger.Debug("HTTPRestRPC", "method", r.URL.Path)
		result, err := unreflectResult(returns)
		if err != nil {
			var statusErr *types.HTTPStatusError
			if goerrors.As(err, &statusErr) {
				if werr := WriteRPCResponseHTTPError(w, statusErr.Code, types.RPCInternalError(types.JSONRPCStringID(""), err)); werr != nil {
					logger.Error("failed to write RPC response", "err", werr)
				}
				return
			}

			if werr := WriteRPCResponseHTTP(w, types.RPCInternalError(types.JSONRPCStringID(""), err)); werr != nil {
				logger.Error("failed to write RPC response", "err", werr)
			}
			return
		}
		if streamable, ok := result.(types.StreamableResult); ok {
			if werr := WriteStreamingRPCResponseHTTP(r, w, types.JSONRPCStringID(""), streamable); werr != nil {
				logger.Error("failed to write RPC response", "err", werr)
			}
			return
		}
		if werr := WriteRPCResponseHTTP(w, types.NewRPCSuccessResponse(types.JSONRPCStringID(""), result)); werr != nil {
			logger.Error("failed to write RPC response", "err", werr)
		}
	}
}

// Convert an http query to a list of properly typed values.
// To be properly decoded the arg must be a concrete type from tendermint (if its an interface).
func httpParamsToArgs(rpcFunc *RPCFunc, r *http.Request) ([]reflect.Value, error) {
	const argsOffset = 1

	paramsMap := make(map[string]json.RawMessage)
	for _, argName := range rpcFunc.argNames {
		arg := GetParam(r, argName)
		if arg == "" {
			// Empty param
			continue
		}

		// Handle hex string
		if strings.HasPrefix(arg, "0x") {
			decoded, err := hex.DecodeString(arg[2:])
			if err != nil {
				return nil, fmt.Errorf("unable to decode hex string: %w", err)
			}

			data, err := amino.MarshalJSON(decoded)
			if err != nil {
				return nil, fmt.Errorf("unable to marshal argument to JSON: %w", err)
			}

			paramsMap[argName] = data

			continue
		}

		// Handle integer string by adding quotes to ensure it is treated as a JSON string.
		// This is required by Amino JSON to unmarshal values into integers.
		if _, err := strconv.Atoi(arg); err == nil {
			// arg is a number, wrap it
			arg = "\"" + arg + "\""
		}

		// Handle invalid JSON: ensure it's wrapped as a JSON-encoded string
		if !json.Valid([]byte(arg)) {
			data, err := amino.MarshalJSON(arg)
			if err != nil {
				return nil, fmt.Errorf("unable to marshal argument to JSON: %w", err)
			}

			paramsMap[argName] = data

			continue
		}

		// Default: treat the argument as a JSON raw message
		paramsMap[argName] = json.RawMessage([]byte(arg))
	}

	return mapParamsToArgs(rpcFunc, paramsMap, argsOffset)
}

// rpc.http
// -----------------------------------------------------------------------------
// rpc.websocket

const (
	defaultWSWriteChanCapacity = 1000
	defaultWSWriteWait         = 10 * time.Second
	defaultWSReadWait          = 30 * time.Second
	defaultWSPingPeriod        = (defaultWSReadWait * 9) / 10
)

// wsStreamRequest carries a single streamable result to be written via
// NextWriter so the body never accumulates in heap as a complete byte slice.
type wsStreamRequest struct {
	id     types.JSONRPCID
	result types.StreamableResult
}

// wsRequest is one element of a message: its request, or the answer to an
// element that does not decode, kept in its place among the others.
type wsRequest struct {
	request types.RPCRequest
	invalid *types.RPCResponse
}

// wsWrite is one message for writeRoutine: responses, or the answers of a
// batch arriving one at a time on batch, written as one JSON array.
type wsWrite struct {
	responses types.RPCResponses
	batch     <-chan types.RPCResponse
}

// A single websocket connection contains listener id, underlying ws
// connection.
//
// In case of an error, the connection is stopped.
type wsConnection struct {
	service.BaseService

	remoteAddr string
	baseConn   *websocket.Conn
	writeChan  chan wsWrite
	streamChan chan wsStreamRequest

	funcMap map[string]*RPCFunc

	// write channel capacity
	writeChanCapacity int

	// each write times out after this.
	writeWait time.Duration

	// Connection times out if we haven't received *anything* in this long, not even pings.
	readWait time.Duration

	// Send pings to server with this period. Must be less than readWait, but greater than zero.
	pingPeriod time.Duration

	// Maximum message size.
	readLimit int64

	// Maximum number of requests in one batch; 0 admits any batch.
	maxBatchRequests int

	// callback which is called upon disconnect
	onDisconnect func(remoteAddr string)

	ctx    context.Context
	cancel context.CancelFunc
}

// NewWSConnection wraps websocket.Conn.
//
// See the commentary on the func(*wsConnection) functions for a detailed
// description of how to configure ping period and pong wait time. NOTE: if the
// write buffer is full, pongs may be dropped, which may cause clients to
// disconnect. see https://github.com/gorilla/websocket/issues/97
func NewWSConnection(
	baseConn *websocket.Conn,
	funcMap map[string]*RPCFunc,
	options ...func(*wsConnection),
) *wsConnection {
	wsc := &wsConnection{
		remoteAddr:        baseConn.RemoteAddr().String(),
		baseConn:          baseConn,
		funcMap:           funcMap,
		writeWait:         defaultWSWriteWait,
		writeChanCapacity: defaultWSWriteChanCapacity,
		readWait:          defaultWSReadWait,
		pingPeriod:        defaultWSPingPeriod,
	}
	for _, option := range options {
		option(wsc)
	}
	wsc.baseConn.SetReadLimit(wsc.readLimit)
	wsc.BaseService = *service.NewBaseService(nil, "wsConnection", wsc)
	return wsc
}

// OnDisconnect sets a callback which is used upon disconnect - not
// Goroutine-safe. Nop by default.
func OnDisconnect(onDisconnect func(remoteAddr string)) func(*wsConnection) {
	return func(wsc *wsConnection) {
		wsc.onDisconnect = onDisconnect
	}
}

// WriteWait sets the amount of time to wait before a websocket write times out.
// It should only be used in the constructor - not Goroutine-safe.
func WriteWait(writeWait time.Duration) func(*wsConnection) {
	return func(wsc *wsConnection) {
		wsc.writeWait = writeWait
	}
}

// WriteChanCapacity sets the capacity of the websocket write channel.
// It should only be used in the constructor - not Goroutine-safe.
func WriteChanCapacity(capacity int) func(*wsConnection) {
	return func(wsc *wsConnection) {
		wsc.writeChanCapacity = capacity
	}
}

// ReadWait sets the amount of time to wait before a websocket read times out.
// It should only be used in the constructor - not Goroutine-safe.
func ReadWait(readWait time.Duration) func(*wsConnection) {
	return func(wsc *wsConnection) {
		wsc.readWait = readWait
	}
}

// PingPeriod sets the duration for sending websocket pings.
// It should only be used in the constructor - not Goroutine-safe.
func PingPeriod(pingPeriod time.Duration) func(*wsConnection) {
	return func(wsc *wsConnection) {
		wsc.pingPeriod = pingPeriod
	}
}

// ReadLimit sets the maximum size for reading message.
// It should only be used in the constructor - not Goroutine-safe.
func ReadLimit(readLimit int64) func(*wsConnection) {
	return func(wsc *wsConnection) {
		wsc.readLimit = readLimit
	}
}

// MaxBatchRequests sets the maximum number of requests in one JSON-RPC batch;
// 0 admits any batch. It should only be used in the constructor - not
// Goroutine-safe.
func MaxBatchRequests(maxBatchRequests int) func(*wsConnection) {
	return func(wsc *wsConnection) {
		wsc.maxBatchRequests = maxBatchRequests
	}
}

// OnStart implements service.Service by starting the read and write routines. It
// blocks until the connection closes.
func (wsc *wsConnection) OnStart() error {
	wsc.writeChan = make(chan wsWrite, wsc.writeChanCapacity)
	wsc.streamChan = make(chan wsStreamRequest, wsc.writeChanCapacity)

	// Read subscriptions/unsubscriptions to events
	go wsc.readRoutine()
	// Write responses, BLOCKING.
	wsc.writeRoutine()

	return nil
}

// OnStop implements service.Service by unsubscribing remoteAddr from all subscriptions.
func (wsc *wsConnection) OnStop() {
	// Both read and write loops close the websocket connection when they exit their loops.
	// The writeChan is never closed, to allow WriteRPCResponses() to fail.

	if wsc.onDisconnect != nil {
		wsc.onDisconnect(wsc.remoteAddr)
	}

	if wsc.ctx != nil {
		wsc.cancel()
	}
}

// GetRemoteAddr returns the remote address of the underlying connection.
// It implements WSRPCConnection
func (wsc *wsConnection) GetRemoteAddr() string {
	return wsc.remoteAddr
}

// WriteRPCResponse pushes a response to the writeChan, and blocks until it is accepted.
// It implements WSRPCConnection. It is Goroutine-safe.
func (wsc *wsConnection) WriteRPCResponses(resp types.RPCResponses) {
	select {
	case <-wsc.Quit():
		return
	case wsc.writeChan <- wsWrite{responses: resp}:
	}
}

// TryWriteRPCResponse attempts to push a response to the writeChan, but does not block.
// It implements WSRPCConnection. It is Goroutine-safe
func (wsc *wsConnection) TryWriteRPCResponses(resp types.RPCResponses) bool {
	select {
	case <-wsc.Quit():
		return false
	case wsc.writeChan <- wsWrite{responses: resp}:
		return true
	default:
		return false
	}
}

// Context returns the connection's context.
// The context is canceled when the client's connection closes.
func (wsc *wsConnection) Context() context.Context {
	if wsc.ctx != nil {
		return wsc.ctx
	}
	wsc.ctx, wsc.cancel = context.WithCancel(context.Background())
	return wsc.ctx
}

// Read from the socket and subscribe to or unsubscribe from events
func (wsc *wsConnection) readRoutine() {
	defer func() {
		if r := recover(); r != nil {
			err, ok := r.(error)
			if !ok {
				err = fmt.Errorf("WSJSONRPC: %v", r)
			}
			wsc.Logger.Error("Panic in WSJSONRPC handler", "err", err, "stack", string(debug.Stack()))
			wsc.WriteRPCResponses(types.RPCResponses{types.RPCInternalError(types.JSONRPCStringID("unknown"), err)})
			go wsc.readRoutine()
		} else {
			wsc.baseConn.Close() //nolint: errcheck
		}
	}()

	wsc.baseConn.SetPongHandler(func(m string) error {
		return wsc.baseConn.SetReadDeadline(time.Now().Add(wsc.readWait))
	})

	telemetryEnabled := telemetry.MetricsEnabled()

	for {
		select {
		case <-wsc.Quit():
			return
		default:
			// reset deadline for every type of message (control or data)
			if err := wsc.baseConn.SetReadDeadline(time.Now().Add(wsc.readWait)); err != nil {
				wsc.Logger.Error("failed to set read deadline", "err", err)
			}
			var in []byte
			_, in, err := wsc.baseConn.ReadMessage()
			if err != nil {
				if websocket.IsCloseError(err, websocket.CloseNormalClosure) {
					wsc.Logger.Debug("Client closed the connection")
				} else {
					wsc.Logger.Error("Failed to read request", "err", err)
				}
				wsc.Stop()
				return
			}

			// Log the request response start time
			responseStart := time.Now()

			// first try to unmarshal the incoming request as an array of RPC requests
			var (
				requests []wsRequest
				isBatch  bool
			)

			// Try to unmarshal as a batch of raw messages first, so that one
			// malformed element does not prevent valid requests from being processed.
			var rawRequests []json.RawMessage
			if err := json.Unmarshal(in, &rawRequests); err == nil {
				if err := batchTooLarge(len(rawRequests), wsc.maxBatchRequests); err != nil {
					wsc.WriteRPCResponses(types.RPCResponses{types.RPCInvalidRequestError(types.JSONRPCStringID(""), err)})

					continue
				}
				isBatch = true
				requests = make([]wsRequest, len(rawRequests))
				for i, raw := range rawRequests {
					if err := json.Unmarshal(raw, &requests[i].request); err != nil {
						invalid := types.RPCInvalidRequestError(
							types.JSONRPCStringID(""),
							errors.Wrap(err, "error unmarshalling request"),
						)
						requests[i].invalid = &invalid
					}
				}
			} else {
				// Next, try to unmarshal as a single request
				var request types.RPCRequest
				if err := json.Unmarshal(in, &request); err != nil {
					wsc.WriteRPCResponses(
						types.RPCResponses{
							types.RPCParseError(
								types.JSONRPCStringID(""),
								errors.Wrap(err, "error unmarshalling request"),
							),
						},
					)

					return
				}

				requests = []wsRequest{{request: request}}
			}

			reply := wsReply{wsc: wsc}
			for _, r := range requests {
				if r.invalid != nil {
					if !reply.add(*r.invalid) {
						return
					}
					continue
				}
				request := r.request
				resp, streamable := wsc.answerRequest(request, isBatch)
				if streamable != nil {
					// Single request: stream via NextWriter so the body never
					// accumulates in heap as a complete byte slice. The writer
					// stops draining streamChan once the connection stops.
					select {
					case <-wsc.Quit():
						return
					case wsc.streamChan <- wsStreamRequest{id: request.ID, result: streamable}:
					}

					continue
				}
				if resp != nil && !reply.add(*resp) {
					return
				}
			}

			// Log telemetry
			if reply.end() && telemetryEnabled {
				metrics.WSRequestTime.Record(
					context.Background(),
					time.Since(responseStart).Milliseconds(),
				)
			}
		}
	}
}

// answerRequest runs request and returns its answer, nil for a notification,
// or the streamable result of a request outside a batch.
func (wsc *wsConnection) answerRequest(request types.RPCRequest, isBatch bool) (resp *types.RPCResponse, streamable types.StreamableResult) {
	if isBatch {
		defer recoverAnswer(wsc.Logger, request.ID, &resp)
	}
	// A Notification is a Request object without an "id" member.
	// The Server MUST NOT reply to a Notification, including those that are within a batch request.
	if request.ID == types.JSONRPCStringID("") {
		wsc.Logger.Debug("Skipping notification JSON-RPC request")

		return nil, nil
	}

	// Now, fetch the RPCFunc and execute it.
	rpcFunc := wsc.funcMap[request.Method]
	if rpcFunc == nil {
		resp := types.RPCMethodNotFoundError(request.ID)
		return &resp, nil
	}

	ctx := &types.Context{JSONReq: &request, WSConn: wsc}
	args := []reflect.Value{reflect.ValueOf(ctx)}
	if len(request.Params) > 0 {
		fnArgs, err := jsonParamsToArgs(rpcFunc, request.Params)
		if err != nil {
			resp := types.RPCInternalError(request.ID, errors.Wrap(err, "error converting json params to arguments"))
			return &resp, nil
		}
		args = append(args, fnArgs...)
	}

	returns := rpcFunc.f.Call(args)

	wsc.Logger.Debug("WSJSONRPC", "method", request.Method)

	result, err := unreflectResult(returns)
	if err != nil {
		resp := types.RPCInternalError(request.ID, err)
		return &resp, nil
	}

	if streamable, ok := result.(types.StreamableResult); ok {
		if !isBatch {
			return nil, streamable
		}
		// A streamed result writes its own compact envelope, which would
		// break the json.MarshalIndent bytes of the batch's one message.
		resp := types.RPCInternalError(
			request.ID,
			errors.New("method returns a streaming result and cannot be served in a batch over WebSocket"),
		)
		return &resp, nil
	}

	answer := types.NewRPCSuccessResponse(request.ID, result)
	return &answer, nil
}

// wsReply sends the answers to one message: none, one as a JSON object, or
// several as one JSON array that writeRoutine writes an answer at a time.
type wsReply struct {
	wsc   *wsConnection
	first *types.RPCResponse
	batch chan types.RPCResponse
}

// add sends resp, holding the first answer until a second one makes the
// message an array. It returns false once the connection has stopped.
func (r *wsReply) add(resp types.RPCResponse) bool {
	if r.batch == nil {
		if r.first == nil {
			r.first = &resp
			return true
		}
		r.batch = make(chan types.RPCResponse)
		select {
		case <-r.wsc.Quit():
			return false
		case r.wsc.writeChan <- wsWrite{batch: r.batch}:
		}
		if !r.send(*r.first) {
			return false
		}
		r.first = nil
	}
	return r.send(resp)
}

func (r *wsReply) send(resp types.RPCResponse) bool {
	select {
	case <-r.wsc.Quit():
		return false
	case r.batch <- resp:
		return true
	}
}

// end finishes the message and reports whether it carried an answer.
func (r *wsReply) end() bool {
	switch {
	case r.batch != nil:
		close(r.batch)
	case r.first != nil:
		r.wsc.WriteRPCResponses(types.RPCResponses{*r.first})
	default:
		return false
	}
	return true
}

// receives on a write channel and writes out on the socket
func (wsc *wsConnection) writeRoutine() {
	pingTicker := time.NewTicker(wsc.pingPeriod)
	defer func() {
		pingTicker.Stop()
		if err := wsc.baseConn.Close(); err != nil {
			wsc.Logger.Error("Error closing connection", "err", err)
		}
	}()

	// https://github.com/gorilla/websocket/issues/97
	pongs := make(chan string, 1)
	wsc.baseConn.SetPingHandler(func(m string) error {
		select {
		case pongs <- m:
		default:
		}
		return nil
	})

	for {
		select {
		case m := <-pongs:
			err := wsc.writeMessageWithDeadline(websocket.PongMessage, []byte(m))
			if err != nil {
				wsc.Logger.Info("Failed to write pong (client may disconnect)", "err", err)
			}
		case <-pingTicker.C:
			err := wsc.writeMessageWithDeadline(websocket.PingMessage, []byte{})
			if err != nil {
				wsc.Logger.Error("Failed to write ping", "err", err)
				wsc.Stop()
				return
			}
		case sr := <-wsc.streamChan:
			if err := wsc.writeStreamingResponse(sr); err != nil {
				wsc.Logger.Error("Failed to write streaming response", "err", err)
				wsc.Stop()
				return
			}
		case m := <-wsc.writeChan:
			if m.batch != nil {
				if err := wsc.writeBatch(m.batch); err != nil {
					wsc.Logger.Error("Failed to write response", "err", err)
					wsc.Stop()
					return
				}

				continue
			}
			msgs := m.responses
			var writeData any

			if len(msgs) == 1 {
				writeData = msgs[0]
			} else {
				writeData = msgs
			}

			jsonBytes, err := json.MarshalIndent(writeData, "", "  ")
			if err != nil {
				wsc.Logger.Error("Failed to marshal RPCResponse to JSON", "err", err)
			} else if err = wsc.writeMessageWithDeadline(websocket.TextMessage, jsonBytes); err != nil {
				wsc.Logger.Error("Failed to write response", "err", err)
				wsc.Stop()
				return
			}
		case <-wsc.Quit():
			return
		}
	}
}

// writeStreamingResponse writes a JSON-RPC success envelope around sr.result
// using NextWriter so the body is written incrementally without buffering the
// whole result in heap. Must only be called from writeRoutine (single writer).
func (wsc *wsConnection) writeStreamingResponse(sr wsStreamRequest) error {
	idBytes, err := json.Marshal(sr.id)
	if err != nil {
		return fmt.Errorf("unable to marshal JSON-RPC id: %w", err)
	}

	if err := wsc.baseConn.SetWriteDeadline(time.Now().Add(wsc.writeWait)); err != nil {
		return err
	}
	w, err := wsc.baseConn.NextWriter(websocket.TextMessage)
	if err != nil {
		return err
	}

	if _, err := fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":`, idBytes); err != nil {
		w.Close()
		return err
	}
	if err := sr.result.StreamJSON(wsc.Context(), w); err != nil {
		w.Close()
		return err
	}
	if _, err := io.WriteString(w, `}`); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

// writeBatch writes the answers arriving on answers as one JSON array message.
// Calls run between two answers, so the write deadline is set before each.
// An error stops the connection, so the writer is closed only on success.
// Must only be called from writeRoutine (single writer).
func (wsc *wsConnection) writeBatch(answers <-chan types.RPCResponse) error {
	w, err := wsc.baseConn.NextWriter(websocket.TextMessage)
	if err != nil {
		return err
	}
	array := batchWriter{w: w}
	for {
		select {
		case <-wsc.Quit():
			return nil
		case resp, ok := <-answers:
			if err := wsc.baseConn.SetWriteDeadline(time.Now().Add(wsc.writeWait)); err != nil {
				return err
			}
			if !ok {
				if err := array.close(); err != nil {
					return err
				}
				return w.Close()
			}
			if err := array.write(resp); err != nil {
				return err
			}
		}
	}
}

// All writes to the websocket must (re)set the write deadline.
// If some writes don't set it while others do, they may timeout incorrectly (https://github.com/tendermint/tendermint/issues/553)
func (wsc *wsConnection) writeMessageWithDeadline(msgType int, msg []byte) error {
	if err := wsc.baseConn.SetWriteDeadline(time.Now().Add(wsc.writeWait)); err != nil {
		return err
	}
	return wsc.baseConn.WriteMessage(msgType, msg)
}

// ----------------------------------------

// WebsocketManager provides a WS handler for incoming connections and passes a
// map of functions along with any additional params to new connections.
// NOTE: The websocket path is defined externally, e.g. in node/node.go
type WebsocketManager struct {
	websocket.Upgrader

	funcMap       map[string]*RPCFunc
	logger        *slog.Logger
	wsConnOptions []func(*wsConnection)
}

// NewWebsocketManager returns a new WebsocketManager that passes a map of
// functions, connection options and logger to new WS connections.
func NewWebsocketManager(funcMap map[string]*RPCFunc, wsConnOptions ...func(*wsConnection)) *WebsocketManager {
	return &WebsocketManager{
		funcMap: funcMap,
		Upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool {
				// TODO ???
				return true
			},
		},
		logger:        log.NewNoopLogger(),
		wsConnOptions: wsConnOptions,
	}
}

// SetLogger sets the logger.
func (wm *WebsocketManager) SetLogger(l *slog.Logger) {
	wm.logger = l
}

// WebsocketHandler upgrades the request/response (via http.Hijack) and starts
// the wsConnection.
func (wm *WebsocketManager) WebsocketHandler(w http.ResponseWriter, r *http.Request) {
	wsConn, err := wm.Upgrade(w, r, nil)
	if err != nil {
		// TODO - return http error
		wm.logger.Error("Failed to upgrade to websocket connection", "err", err)
		return
	}

	// register connection
	con := NewWSConnection(wsConn, wm.funcMap, wm.wsConnOptions...)
	con.SetLogger(wm.logger.With("remote", wsConn.RemoteAddr()))
	wm.logger.Info("New websocket connection", "remote", con.remoteAddr)
	err = con.Start() // Blocking
	if err != nil {
		wm.logger.Error("Error starting connection", "err", err)
	}
}

// rpc.websocket
// -----------------------------------------------------------------------------

// NOTE: assume returns is result struct and error. If error is not nil, return it
func unreflectResult(returns []reflect.Value) (any, error) {
	errV := returns[1]
	if errVI := errV.Interface(); errVI != nil {
		return nil, errors.NewWithData(errVI)
	}
	rv := returns[0]
	// If the result is a registered interface, we need a pointer to it so
	// we can marshal with type info.
	if rv.Kind() == reflect.Interface {
		rvp := reflect.New(rv.Type())
		rvp.Elem().Set(rv)
		return rvp.Interface(), nil
	} else {
		return rv.Interface(), nil
	}
}

// writes a list of available rpc endpoints as an html page. The links are
// path-absolute, so nothing from the request, its Host header included,
// reaches the page.
func writeListOfEndpoints(w http.ResponseWriter, funcMap map[string]*RPCFunc) {
	noArgNames := []string{}
	argNames := []string{}
	for name, funcData := range funcMap {
		if len(funcData.args) == 0 {
			noArgNames = append(noArgNames, name)
		} else {
			argNames = append(argNames, name)
		}
	}
	sort.Strings(noArgNames)
	sort.Strings(argNames)
	buf := new(bytes.Buffer)
	buf.WriteString("<html><body>")
	buf.WriteString("<br>Available endpoints:<br>")

	for _, name := range noArgNames {
		link := "/" + name
		fmt.Fprintf(buf, "<a href=\"%s\">%s</a></br>", link, link)
	}

	buf.WriteString("<br>Endpoints that require arguments:<br>")
	for _, name := range argNames {
		var link strings.Builder
		link.WriteString("/" + name + "?")
		funcData := funcMap[name]
		for i, argName := range funcData.argNames {
			link.WriteString(argName + "=_")
			if i < len(funcData.argNames)-1 {
				link.WriteString("&")
			}
		}
		fmt.Fprintf(buf, "<a href=\"%s\">%s</a></br>", link.String(), link.String())
	}
	buf.WriteString("</body></html>")
	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(200)
	w.Write(buf.Bytes()) //nolint: errcheck
}
