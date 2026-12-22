package vm

import (
	"bytes"
	"encoding/json"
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
	// Non-nil defaults distinguish omitted fields from explicit null.
	input := struct {
		QueryCallRequest
		Args   []*string `json:"args"`
		Caller *string   `json:"caller"`
	}{Args: []*string{}, Caller: new(string)}

	dec := json.NewDecoder(bytes.NewReader(req.Data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil || input.Args == nil || input.Caller == nil || dec.Decode(new(any)) != io.EOF {
		return sdk.ABCIResponseQueryFromError(ErrInvalidExpr("invalid qcall JSON"))
	}
	call := input.QueryCallRequest
	call.Caller = *input.Caller
	call.Args = make([]string, len(input.Args))
	for i, arg := range input.Args {
		if arg == nil {
			return sdk.ABCIResponseQueryFromError(ErrInvalidExpr("qcall arguments must be strings"))
		}
		call.Args[i] = *arg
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

// QueryCall calls an exported function and returns typed text.
func (vm *VMKeeper) QueryCall(ctx sdk.Context, req QueryCallRequest) (string, error) {
	return vm.withQueryCallMachine(ctx, req, queryText)
}

// QueryCallJSON calls an exported function and returns Amino JSON.
func (vm *VMKeeper) QueryCallJSON(ctx sdk.Context, req QueryCallRequest) (string, error) {
	return vm.withQueryCallMachine(ctx, req, queryJSON)
}

// QueryCallString calls an exported function and extracts a single string.
func (vm *VMKeeper) QueryCallString(ctx sdk.Context, pkgPath, fn string, args []string) (string, error) {
	return vm.withQueryCallMachine(ctx, QueryCallRequest{PkgPath: pkgPath, Func: fn, Args: args}, queryString)
}

func (vm *VMKeeper) withQueryCallMachine(ctx sdk.Context, req QueryCallRequest, format queryFormatter) (string, error) {
	if _, internal := gno.IsInternalPath(req.PkgPath); internal || (!gno.IsRealmPath(req.PkgPath) && !gno.IsPPackagePath(req.PkgPath)) {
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
			return "", ErrInvalidExpr("wrong number of arguments")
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
			tv, err := convertArg(m.Alloc, s, typ)
			if err != nil {
				m.Alloc.PopAnchor()
				return "", ErrInvalidExpr(fmt.Sprintf("argument %d: %s", i, err))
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
