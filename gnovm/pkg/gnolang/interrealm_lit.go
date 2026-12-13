package gnolang

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

// checkLitRealmResults reports each function literal whose result type holds
// realm. By type only: `any`, a method or a captured variable are covered at
// run time. Deploy gate, not preprocess, so stored code is never re-judged.
func checkLitRealmResults(fset *token.FileSet, files []*ast.File, info *types.Info, own *types.Package) []error {
	var errs []error
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.FuncLit)
			if !ok || lit.Type.Results == nil {
				return true
			}
			for _, fd := range lit.Type.Results.List {
				if t := info.TypeOf(fd.Type); typeHoldsRealm(t, map[types.Type]bool{}) {
					errs = append(errs, types.Error{
						Fset: fset, Pos: fd.Type.Pos(),
						Msg: fmt.Sprintf("a function literal's result cannot hold a realm value: %s", types.TypeString(t, types.RelativeTo(own))),
					})
				}
			}
			return true
		})
	}
	return errs
}

// typeHoldsRealm reports whether t is realm under any name (an interface with
// gno0p9's unexported seal method) or holds one by value, pointer or result.
func typeHoldsRealm(t types.Type, seen map[types.Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	seen[t] = true
	switch u := types.Unalias(t).(type) {
	case *types.Named:
		return typeHoldsRealm(u.Underlying(), seen)
	case *types.Interface:
		for m := range u.Methods() {
			if m.Name() == "seal" && m.Pkg() != nil && m.Pkg().Path() == "gnobuiltins/gno0p9" {
				return true
			}
		}
	case *types.Pointer:
		return typeHoldsRealm(u.Elem(), seen)
	case *types.Array:
		return typeHoldsRealm(u.Elem(), seen)
	case *types.Slice:
		return typeHoldsRealm(u.Elem(), seen)
	case *types.Map:
		return typeHoldsRealm(u.Key(), seen) || typeHoldsRealm(u.Elem(), seen)
	case *types.Struct:
		for field := range u.Fields() {
			if typeHoldsRealm(field.Type(), seen) {
				return true
			}
		}
	case *types.Signature:
		for v := range u.Results().Variables() {
			if typeHoldsRealm(v.Type(), seen) {
				return true
			}
		}
	}
	return false
}
