package gnolang

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

// checkLitRealmResults reports each function literal whose result type holds
// realm. By type only: `any`, a named type's method, a captured variable, an
// out-parameter or a callback sink are covered at run time. Deploy gate, not
// preprocess, so stored code is never re-judged.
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
// gno0p9's unexported seal method) or holds one by value, pointer, element,
// field, or function or interface-method result. Parameters are not walked:
// realm-typed fields in a context struct a callable takes are ordinary code.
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
			if typeHoldsRealm(m.Type(), seen) {
				return true
			}
		}
		for e := range u.EmbeddedTypes() {
			if typeHoldsRealm(e, seen) {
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
	case *types.Chan:
		return typeHoldsRealm(u.Elem(), seen)
	case *types.Struct:
		for field := range u.Fields() {
			if typeHoldsRealm(field.Type(), seen) {
				return true
			}
		}
	case *types.Tuple:
		for v := range u.Variables() {
			if typeHoldsRealm(v.Type(), seen) {
				return true
			}
		}
	case *types.Signature:
		return typeHoldsRealm(u.Results(), seen)
	case *types.TypeParam:
		return typeHoldsRealm(u.Constraint(), seen)
	case *types.Union:
		for term := range u.Terms() {
			if typeHoldsRealm(term.Type(), seen) {
				return true
			}
		}
	}
	return false
}
