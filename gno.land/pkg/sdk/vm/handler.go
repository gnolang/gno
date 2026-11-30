package vm

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/version"
)

type vmHandler struct {
	vm *VMKeeper
}

// NewHandler returns a handler for "vm" type messages.
func NewHandler(vm *VMKeeper) vmHandler {
	return vmHandler{
		vm: vm,
	}
}

func (vh vmHandler) Process(ctx sdk.Context, msg std.Msg) sdk.Result {
	switch msg := msg.(type) {
	case MsgAddPackage:
		return vh.handleMsgAddPackage(ctx, msg)
	case MsgCall:
		return vh.handleMsgCall(ctx, msg)
	case MsgRun:
		return vh.handleMsgRun(ctx, msg)
	case MsgEnablePackage:
		return vh.handleMsgEnablePackage(ctx, msg)
	case MsgRejectPackage:
		return vh.handleMsgRejectPackage(ctx, msg)
	default:
		errMsg := fmt.Sprintf("unrecognized vm message type: %T", msg)
		return abciResult(std.ErrUnknownRequest(errMsg))
	}
}

// Handle MsgAddPackage.
func (vh vmHandler) handleMsgAddPackage(ctx sdk.Context, msg MsgAddPackage) sdk.Result {
	err := vh.vm.AddPackage(ctx, msg)
	if err != nil {
		return abciResult(err)
	}
	return sdk.Result{}
}

// Handle MsgCall.
func (vh vmHandler) handleMsgCall(ctx sdk.Context, msg MsgCall) (res sdk.Result) {
	resstr, err := vh.vm.Call(ctx, msg)
	if err != nil {
		return abciResult(err)
	}
	res.Data = []byte(resstr)
	return
}

// Handle MsgRun.
func (vh vmHandler) handleMsgRun(ctx sdk.Context, msg MsgRun) (res sdk.Result) {
	resstr, err := vh.vm.Run(ctx, msg)
	if err != nil {
		return abciResult(err)
	}
	res.Data = []byte(resstr)
	return
}

// Handle MsgEnablePackage.
func (vh vmHandler) handleMsgEnablePackage(ctx sdk.Context, msg MsgEnablePackage) sdk.Result {
	err := vh.vm.EnablePackage(ctx, msg)
	if err != nil {
		return abciResult(err)
	}
	return sdk.Result{}
}

// Handle MsgRejectPackage.
func (vh vmHandler) handleMsgRejectPackage(ctx sdk.Context, msg MsgRejectPackage) sdk.Result {
	err := vh.vm.RejectPackage(ctx, msg)
	if err != nil {
		return abciResult(err)
	}
	return sdk.Result{}
}

// ----------------------------------------
// Query

// query paths
const (
	QueryRender       = "qrender"
	QueryFuncs        = "qfuncs"
	QueryEval         = "qeval"
	QueryEvalJSON     = "qeval_json"
	QueryObjectJSON   = "qobject_json"
	QueryObjectBinary = "qobject_binary"
	QueryFile         = "qfile"
	QueryDoc          = "qdoc"
	QueryPaths        = "qpaths"
	QueryStorage      = "qstorage"
	QueryPkgJSON      = "qpkg_json"
	QueryTypeJSON     = "qtype_json"
	// QueryPackageMetaJSON reports a path's status and submit-time metadata.
	// Distinct from QueryPkgJSON, which dumps a live package's variables and
	// cannot answer for one that is not live yet.
	QueryPackageMetaJSON = "qpkgmeta_json"
	// QueryInertPaths lists what is awaiting approval. Separate from QueryPaths,
	// which ranges the live key space and cannot see it.
	QueryInertPaths    = "qinertpaths"
	QueryLatestVersion = "qlatestversion"
)

// queryEndpoint returns the endpoint Query serves for path: its second
// segment, cut at '?'. ok is false when Query serves nothing for path.
func queryEndpoint(path string) (endpoint string, ok bool) {
	endpoint, ok = secondPart(path)
	if i := strings.IndexByte(endpoint, '?'); i >= 0 { // cut query
		endpoint = endpoint[:i]
	}
	return endpoint, ok
}

// QueryRunsCode implements abci.CodeExecutionQuerier: these endpoints run code
// in a machine, through withQueryEvalMachine.
func (vh vmHandler) QueryRunsCode(path string) bool {
	endpoint, ok := queryEndpoint(path)
	if !ok {
		return false
	}
	switch endpoint {
	case QueryRender, QueryEval, QueryEvalJSON:
		return true
	}
	return false
}

func (vh vmHandler) Query(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	endpoint, ok := queryEndpoint(req.Path)
	if !ok {
		panic("should not happen")
	}
	// A case that runs code in a machine also belongs in QueryRunsCode.
	switch endpoint {
	case QueryRender:
		res = vh.queryRender(ctx, req)
	case QueryFuncs:
		res = vh.queryFuncs(ctx, req)
	case QueryEval:
		res = vh.queryEval(ctx, req)
	case QueryEvalJSON:
		res = vh.queryEvalJSON(ctx, req)
	case QueryObjectJSON:
		res = vh.queryObjectJSON(ctx, req)
	case QueryObjectBinary:
		res = vh.queryObjectBinary(ctx, req)
	case QueryFile:
		res = vh.queryFile(ctx, req)
	case QueryDoc:
		res = vh.queryDoc(ctx, req)
	case QueryPaths:
		res = vh.queryPaths(ctx, req)
	case QueryStorage:
		res = vh.queryStorage(ctx, req)
	case QueryPkgJSON:
		res = vh.queryPkg(ctx, req)
	case QueryPackageMetaJSON:
		res = vh.queryPackageMeta(ctx, req)
	case QueryInertPaths:
		res = vh.queryInertPaths(ctx, req)
	case QueryTypeJSON:
		res = vh.queryType(ctx, req)
	case QueryLatestVersion:
		res = vh.queryLatestVersion(ctx, req)
	default:
		second, _ := secondPart(req.Path)
		return sdk.ABCIResponseQueryFromError(
			std.ErrUnknownRequest(fmt.Sprintf(
				"unknown vm query endpoint %s in %s",
				second, req.Path)))
	}

	// The one cap on every endpoint's answer, envelopes included. Nothing
	// writes res.Data after this.
	return capQueryOutput(res)
}

// capQueryOutput replaces an answer longer than maxQueryOutputBytes with an
// ExportSizeExceededError. It runs after the query, so it bounds what one
// answer adds to a batch, not what a single query allocates: the renderers
// that can amplify their input stop at the same cap while writing.
func capQueryOutput(res abci.ResponseQuery) abci.ResponseQuery {
	if maxQueryOutputBytes <= 0 || int64(len(res.Data)) <= maxQueryOutputBytes {
		return res
	}
	return sdk.ABCIResponseQueryFromError(ErrExportSizeExceeded(fmt.Sprintf(
		"response size %d exceeds %d bytes", len(res.Data), maxQueryOutputBytes)))
}

// queryRender calls .Render(<path>) in readonly mode.
func (vh vmHandler) queryRender(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	reqData := string(req.Data)
	dot := strings.IndexByte(reqData, ':')
	if dot < 0 {
		panic("expected <pkgpath>:<path> syntax in query input data")
	}

	pkgPath, path := reqData[:dot], reqData[dot+1:]
	expr := fmt.Sprintf("Render(%q)", path)
	result, err := vh.vm.QueryEvalString(ctx, pkgPath, expr)
	if err != nil {
		if strings.Contains(err.Error(), "Render not declared") {
			err = NoRenderDeclError{}
		}
		res = sdk.ABCIResponseQueryFromError(err)
		return
	}

	// Refuse before the copy below: the cap after dispatch would only see the
	// answer once it had been copied, doubling a large Render result.
	if maxQueryOutputBytes > 0 && int64(len(result)) > maxQueryOutputBytes {
		return sdk.ABCIResponseQueryFromError(abciExportErr(errQueryOutputExceeded))
	}
	res.Data = []byte(result)
	return
}

// queryFuncs returns public facing function signatures as JSON.
func (vh vmHandler) queryFuncs(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	pkgPath := string(req.Data)
	fsigs, err := vh.vm.QueryFuncs(ctx, pkgPath)
	if err != nil {
		return sdk.ABCIResponseQueryFromError(err)
	}
	// Same output as fsigs.JSON(), stopped at the response cap.
	bz, err := marshalJSONCapped(maxQueryOutputBytes, amino.MarshalJSONTo, fsigs)
	if err != nil {
		return sdk.ABCIResponseQueryFromError(abciExportErr(err))
	}
	res.Data = bz
	return
}

// pathsLimit reads ?limit= from a query path, defaulted and capped.
//
// maxLimit paths of std.PkgPathLimit bytes plus a newline each come to about
// 2.5 MB, past the output cap, so qpaths and qinertpaths answer only the
// leading paths that fit it (see joinPathsCapped).
//
// XXX: implement pagination
func pathsLimit(reqPath string) (int, error) {
	const defaultLimit = 1_000
	const maxLimit = 10_000

	var query string
	if _, after, ok := strings.Cut(reqPath, "?"); ok {
		query = after
	}
	params, _ := url.ParseQuery(query)

	limit := defaultLimit
	if l := params.Get("limit"); len(l) > 0 {
		var err error
		if limit, err = strconv.Atoi(l); err != nil {
			return 0, fmt.Errorf("invalid limit argument")
		}
		limit = min(limit, maxLimit)
	}
	return limit, nil
}

// joinPathsCapped joins paths with newlines, stopping before the first path that
// would take the answer past maxQueryOutputBytes, so a long listing is cut
// rather than refused by capQueryOutput.
func joinPathsCapped(paths []string) []byte {
	n := -1
	for i, p := range paths {
		n += len(p) + 1
		if maxQueryOutputBytes > 0 && int64(n) > maxQueryOutputBytes {
			paths = paths[:i]
			break
		}
	}
	return []byte(strings.Join(paths, "\n"))
}

// queryPaths retrieves paginated package paths based on request data.
// data can be username prefixed by a @ or a path prefix.
func (vh vmHandler) queryPaths(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	limit, err := pathsLimit(req.Path)
	if err != nil {
		return sdk.ABCIResponseQueryFromError(err)
	}

	paths, err := vh.vm.QueryPaths(ctx, string(req.Data), limit)
	if err != nil {
		return sdk.ABCIResponseQueryFromError(err)
	}

	res.Data = joinPathsCapped(paths)
	return
}

// queryEval evaluates any expression in readonly mode and returns the results.
func (vh vmHandler) queryEval(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	pkgPath, expr := parseQueryEvalData(string(req.Data))
	result, err := vh.vm.QueryEval(ctx, pkgPath, expr)
	if err != nil {
		res = sdk.ABCIResponseQueryFromError(err)
		return
	}
	res.Data = []byte(result)
	return
}

// queryEvalJSON evaluates any expression in readonly mode and returns JSON results.
func (vh vmHandler) queryEvalJSON(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	pkgPath, expr := parseQueryEvalData(string(req.Data))
	result, err := vh.vm.QueryEvalJSON(ctx, pkgPath, expr)
	if err != nil {
		res = sdk.ABCIResponseQueryFromError(err)
		return
	}
	res.Data = []byte(result)
	return
}

// queryObjectJSON retrieves a persisted object by ObjectID and returns its Amino JSON representation.
func (vh vmHandler) queryObjectJSON(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	oidStr := string(req.Data)
	result, err := vh.vm.QueryObjectJSON(ctx, oidStr)
	if err != nil {
		res = sdk.ABCIResponseQueryFromError(err)
		return
	}
	res.Data = []byte(result)
	return
}

// queryObjectBinary retrieves a persisted object by ObjectID and returns its Amino binary representation.
func (vh vmHandler) queryObjectBinary(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	oidStr := string(req.Data)
	result, err := vh.vm.QueryObjectBinary(ctx, oidStr)
	if err != nil {
		res = sdk.ABCIResponseQueryFromError(err)
		return
	}
	res.Data = result
	return
}

// parseQueryEval parses the input string of vm/qeval. It takes the first dot
// after the first slash (if any) to separe the pkgPath and the expr.
// For instance, in gno.land/r/realm.MyFunction(), gno.land/r/realm is the
// pkgPath,and MyFunction() is the expr.
func parseQueryEvalData(data string) (pkgPath, expr string) {
	slash := strings.IndexByte(data, '/')
	if slash >= 0 {
		pkgPath += data[:slash]
		data = data[slash:]
	}
	dot := strings.IndexByte(data, '.')
	if dot < 0 {
		panic(panicInvalidQueryEvalData)
	}
	pkgPath += data[:dot]
	expr = data[dot+1:]
	return
}

const (
	panicInvalidQueryEvalData = "expected <pkgpath>.<expression> syntax in query input data"
)

// queryFile returns the file bytes, or list of files if directory.
// if file, res.Value is []byte("file").
// if dir, res.Value is []byte("dir").
func (vh vmHandler) queryFile(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	filepath := string(req.Data)
	result, err := vh.vm.QueryFile(ctx, filepath)
	if err != nil {
		res = sdk.ABCIResponseQueryFromError(err)
		return
	}
	res.Data = []byte(result)
	return
}

// queryDoc returns the JSON of the doc for a given pkgpath, suitable for printing
func (vh vmHandler) queryDoc(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	filepath := string(req.Data)
	jsonDoc, err := vh.vm.QueryDoc(ctx, filepath)
	if err != nil {
		res = sdk.ABCIResponseQueryFromError(err)
		return
	}
	// Same output as jsonDoc.JSON(), stopped at the response cap.
	bz, err := marshalJSONCapped(maxQueryOutputBytes, amino.MarshalJSONTo, jsonDoc)
	if err != nil {
		return sdk.ABCIResponseQueryFromError(abciExportErr(err))
	}
	res.Data = bz
	return
}

// queryStorage returns the storage size and deposit for a realm
func (vh vmHandler) queryStorage(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	pkgpath := string(req.Data)
	result, err := vh.vm.QueryStorage(ctx, pkgpath)
	if err != nil {
		res = sdk.ABCIResponseQueryFromError(err)
		return
	}
	res.Data = []byte(result)
	return
}

// queryLatestVersion returns the latest deployed version for a base package path.
func (vh vmHandler) queryLatestVersion(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	basePath := string(req.Data)
	result, err := vh.vm.QueryLatestVersion(ctx, basePath)
	if err != nil {
		return sdk.ABCIResponseQueryFromError(err)
	}
	bz, err := json.Marshal(result)
	if err != nil {
		return sdk.ABCIResponseQueryFromError(err)
	}
	res.Data = bz
	res.Height = req.Height
	return
}

// queryPkg returns the named block variables of a package as Amino JSON.
// queryInertPaths answers vm/qinertpaths, newline-separated like vm/qpaths.
func (vh vmHandler) queryInertPaths(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	limit, err := pathsLimit(req.Path)
	if err != nil {
		return sdk.ABCIResponseQueryFromError(err)
	}

	paths, err := vh.vm.QueryInertPaths(ctx, string(req.Data), limit)
	if err != nil {
		return sdk.ABCIResponseQueryFromError(err)
	}
	res.Data = joinPathsCapped(paths)
	return
}

// queryPackageMeta answers vm/qpkgmeta_json. An unknown path is a successful
// response with status "absent", so a caller can tell it from a node that would
// not answer.
func (vh vmHandler) queryPackageMeta(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	result, err := vh.vm.QueryPackageMeta(ctx, string(req.Data))
	if err != nil {
		res = sdk.ABCIResponseQueryFromError(err)
		return
	}
	res.Data = []byte(result)
	return
}

func (vh vmHandler) queryPkg(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	pkgPath := string(req.Data)
	result, err := vh.vm.QueryPkg(ctx, pkgPath)
	if err != nil {
		res = sdk.ABCIResponseQueryFromError(err)
		return
	}
	res.Data = []byte(result)
	return
}

// queryType returns a type definition by TypeID as Amino JSON.
func (vh vmHandler) queryType(ctx sdk.Context, req abci.RequestQuery) (res abci.ResponseQuery) {
	// Recover from panics (e.g. stack overflow from circular type references
	// like time.Time) so the server stays alive.
	defer func() {
		if r := recover(); r != nil {
			res = sdk.ABCIResponseQueryFromError(
				fmt.Errorf("queryType panic for %q: %v", string(req.Data), r))
		}
	}()

	tidStr := string(req.Data)
	result, err := vh.vm.QueryType(ctx, tidStr)
	if err != nil {
		res = sdk.ABCIResponseQueryFromError(err)
		return
	}
	res.Data = []byte(result)
	return
}

// ----------------------------------------
// misc

func abciResult(err error) sdk.Result {
	res := sdk.ABCIResultFromError(err)
	res.Info += "vm.version=" + version.Version
	return res
}

// returns the second component of a path, and false when the first
// component is not "vm".
func secondPart(path string) (string, bool) {
	parts := strings.Split(path, "/")
	if len(parts) < 2 {
		return "", true
	}
	return parts[1], parts[0] == "vm"
}
