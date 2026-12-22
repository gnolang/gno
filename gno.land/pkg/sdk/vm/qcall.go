package vm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"io"

	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/std"
)

const maxQueryCallDataBytes = 256 << 10

// QueryCallRequest describes a read-only call. Caller is unauthenticated.
type QueryCallRequest struct {
	PkgPath string   `json:"pkg_path"`
	Func    string   `json:"func"`
	Args    []string `json:"args,omitempty"`
	Caller  string   `json:"caller,omitempty"`
}

func (vh vmHandler) queryCall(ctx sdk.Context, req abci.RequestQuery, asJSON bool) abci.ResponseQuery {
	if len(req.Data) > maxQueryCallDataBytes {
		return sdk.ABCIResponseQueryFromError(ErrInvalidExpr("qcall request exceeds 256 KiB"))
	}
	call, err := decodeQueryCall(req.Data)
	if err != nil {
		return sdk.ABCIResponseQueryFromError(err)
	}
	run := vh.vm.QueryCall
	if asJSON {
		run = vh.vm.QueryCallJSON
	}
	result, err := run(ctx, call)
	if err != nil {
		return sdk.ABCIResponseQueryFromError(err)
	}
	var res abci.ResponseQuery
	res.Data = []byte(result)
	return res
}

var errQueryCallJSON = ErrInvalidExpr("invalid qcall JSON")

// decodeQueryCall walks the keys itself because struct decoding folds case and
// accepts repeated keys. Explicit null args or caller are rejected.
func decodeQueryCall(data []byte) (call QueryCallRequest, err error) {
	invalid := errQueryCallJSON
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return call, invalid
	}
	args, caller := []*string{}, new(string)
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		key, _ := tok.(string)
		if err != nil || seen[key] {
			return call, invalid
		}
		seen[key] = true
		var dst any
		switch key {
		case "pkg_path":
			dst = &call.PkgPath
		case "func":
			dst = &call.Func
		case "args":
			dst = &args
		case "caller":
			dst = &caller
		default:
			return call, invalid
		}
		if dec.Decode(dst) != nil {
			return call, invalid
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') || args == nil || caller == nil {
		return call, invalid
	}
	if _, err := dec.Token(); err != io.EOF {
		return call, invalid
	}
	call.Caller = *caller
	call.Args = make([]string, len(args))
	for i, arg := range args {
		if arg == nil {
			return call, ErrInvalidExpr("qcall arguments must be strings")
		}
		call.Args[i] = *arg
	}
	return call, nil
}

// QueryCall calls an exported function and returns typed text.
func (vm *VMKeeper) QueryCall(ctx sdk.Context, req QueryCallRequest) (string, error) {
	return vm.queryPublicCall(ctx, req, queryText)
}

// QueryCallJSON calls an exported function and returns Amino JSON.
func (vm *VMKeeper) QueryCallJSON(ctx sdk.Context, req QueryCallRequest) (string, error) {
	return vm.queryPublicCall(ctx, req, queryJSON)
}

// Like MsgCall, structured calls reject internal packages.
func (vm *VMKeeper) queryPublicCall(ctx sdk.Context, req QueryCallRequest, format queryFormatter) (string, error) {
	if _, internal := gno.IsInternalPath(req.PkgPath); internal {
		return "", ErrInvalidPkgPath(req.PkgPath)
	}
	return vm.withQueryCallMachine(ctx, req, format, convertArg)
}

var errArgCount = ErrInvalidExpr("wrong number of arguments")

// QueryRender calls Render with a path and extracts a single string.
func (vm *VMKeeper) QueryRender(ctx sdk.Context, pkgPath, path string) (string, error) {
	res, err := vm.withQueryCallMachine(ctx, QueryCallRequest{PkgPath: pkgPath, Func: "Render", Args: []string{path}}, queryString, renderPathArg)
	if errors.Is(err, FuncNotDeclaredError{}) || errors.Is(err, errArgCount) {
		err = NoRenderDeclError{}
	}
	return res, err
}

func renderPathArg(alloc *gno.Allocator, path string, t gno.Type) (gno.TypedValue, error) {
	base := gno.BaseOf(t)
	if base != gno.StringType {
		it, ok := base.(*gno.InterfaceType)
		if !ok || !it.IsEmptyInterface() || it.Generic != "" {
			return gno.TypedValue{}, NoRenderDeclError{}
		}
		// EvalCall expects an interface argument's concrete dynamic type.
		t = gno.StringType
	}
	return gno.TypedValue{T: t, V: alloc.NewString(path)}, nil
}

type argConverter func(*gno.Allocator, string, gno.Type) (gno.TypedValue, error)

func (vm *VMKeeper) withQueryCallMachine(ctx sdk.Context, req QueryCallRequest, format queryFormatter, convert argConverter) (string, error) {
	if !gno.IsRealmPath(req.PkgPath) && !gno.IsPPackagePath(req.PkgPath) {
		return "", ErrInvalidPkgPath(req.PkgPath)
	}
	if !token.IsIdentifier(req.Func) || !token.IsExported(req.Func) {
		return "", ErrInvalidExpr("expected an exported function name")
	}
	var caller crypto.Bech32Address
	if req.Caller != "" {
		addr, err := crypto.AddressFromBech32(req.Caller)
		if err != nil || string(addr.Bech32()) != req.Caller {
			return "", std.ErrInvalidAddress("expected canonical bech32 caller")
		}
		caller = crypto.Bech32Address(req.Caller)
	}
	return vm.withQueryMachine(ctx, req.PkgPath, caller, func(m *gno.Machine) (string, error) {
		fv := m.LookupPackageFunc(gno.Name(req.Func))
		if fv == nil {
			return "", ErrFuncNotDeclared(req.Func, req.PkgPath)
		}
		ft := fv.GetType(m.Store)
		crossing := fv.IsCrossing()
		offset := 0
		if crossing {
			offset = 1
		}
		n := len(req.Args) + offset
		fixed := len(ft.Params)
		var variadic gno.Type
		if ft.HasVarg() {
			fixed--
			variadic = ft.Params[fixed].Type.(*gno.SliceType).Elt
		}
		if n < fixed || (variadic == nil && n != fixed) {
			return "", errArgCount
		}
		target := m.Package
		if crossing {
			// Like MsgCall, enter from an empty package so the stack walk sees the origin caller.
			m.SetActivePackage(gno.NewPackageNode("main", "", nil).NewPackage(m.Alloc))
		}
		args := make([]gno.TypedValue, n)
		// A later conversion can trigger GC before EvalCall pushes these values.
		m.Alloc.PushAnchor(args)
		for i, s := range req.Args {
			j := i + offset
			typ := variadic
			if j < fixed {
				typ = ft.Params[j].Type
			}
			tv, err := convert(m.Alloc, s, typ)
			if err != nil {
				m.Alloc.PopAnchor()
				if _, ok := err.(argError); ok {
					err = ErrInvalidExpr(fmt.Sprintf("argument %d: %s", i, err))
				}
				return "", err
			}
			args[j] = tv
		}
		m.Alloc.PopAnchor()
		results := m.EvalCall(fv, args)
		if crossing {
			m.SetActivePackage(target) // JSON formatting may evaluate Error() in the target.
		}
		return format(m, results, ft)
	})
}
