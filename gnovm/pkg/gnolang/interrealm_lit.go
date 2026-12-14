package gnolang

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

// checkLitRealmResults reports each function literal whose result type holds
// realm. By type only: `any`, a method, a captured variable or a callback sink
// are covered at run time. Deploy gate, not preprocess, so stored code is never
// re-judged.
func checkLitRealmResults(fset *token.FileSet, files []*ast.File, info *types.Info, own *types.Package) []error {
	var errs []error
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.FuncLit)
			if !ok || lit.Type.Results == nil {
				return true
			}
			for _, fd := range lit.Type.Results.List {
				if t := info.TypeOf(fd.Type); typeHoldsRealm(t, newRealmWalk(own)) {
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

type realmWalk struct {
	own   *types.Package
	pos   map[types.Type]bool
	neg   map[types.Type]bool
	write map[types.Type]bool
}

func newRealmWalk(own *types.Package) realmWalk {
	return realmWalk{
		own:   own,
		pos:   map[types.Type]bool{},
		neg:   map[types.Type]bool{},
		write: map[types.Type]bool{},
	}
}

// typeHoldsRealm reports whether t is realm under any name (an interface with
// gno0p9's unexported seal method) or can deliver one to its holder by value,
// pointer, channel, interface/function result, or callable out-parameter.
func typeHoldsRealm(t types.Type, w realmWalk) bool {
	if t == nil || w.pos[t] {
		return false
	}
	w.pos[t] = true
	switch u := types.Unalias(t).(type) {
	case *types.Named:
		return typeHoldsRealm(u.Underlying(), w)
	case *types.Interface:
		for m := range u.Methods() {
			if m.Name() == "seal" && m.Pkg() != nil && m.Pkg().Path() == "gnobuiltins/gno0p9" {
				return true
			}
			if typeHoldsRealm(m.Type(), w) {
				return true
			}
		}
		for e := range u.EmbeddedTypes() {
			if typeHoldsRealm(e, w) {
				return true
			}
		}
	case *types.Pointer:
		return typeHoldsRealm(u.Elem(), w)
	case *types.Array:
		return typeHoldsRealm(u.Elem(), w)
	case *types.Slice:
		return typeHoldsRealm(u.Elem(), w)
	case *types.Map:
		return typeHoldsRealm(u.Key(), w) || typeHoldsRealm(u.Elem(), w)
	case *types.Chan:
		if u.Dir() == types.SendOnly {
			return typeAcceptsRealmOut(u.Elem(), w)
		}
		return typeHoldsRealm(u.Elem(), w)
	case *types.Struct:
		for field := range u.Fields() {
			if typeHoldsRealm(field.Type(), w) {
				return true
			}
		}
	case *types.Tuple:
		for v := range u.Variables() {
			if typeHoldsRealm(v.Type(), w) {
				return true
			}
		}
	case *types.Signature:
		for v := range u.Results().Variables() {
			if typeHoldsRealm(v.Type(), w) {
				return true
			}
		}
		for v := range u.Params().Variables() {
			if typeAcceptsRealmOut(v.Type(), w) {
				return true
			}
		}
	case *types.TypeParam:
		return typeHoldsRealm(u.Constraint(), w)
	case *types.Union:
		for term := range u.Terms() {
			if typeHoldsRealm(term.Type(), w) {
				return true
			}
		}
	}
	return false
}

// typeAcceptsRealmOut reports whether passing a value of t into a callable lets
// code in w.own write a realm value back to the caller (via a pointer, slice,
// map, or sendable channel). Plain by-value realm inputs (e.g. func(cur realm)),
// callback parameters (e.g. func(cur realm) error), and foreign structs whose
// only realm fields are unexported (e.g. *testing.T) return false.
func typeAcceptsRealmOut(t types.Type, w realmWalk) bool {
	if t == nil || w.neg[t] {
		return false
	}
	w.neg[t] = true
	switch u := types.Unalias(t).(type) {
	case *types.Named:
		return typeAcceptsRealmOut(u.Underlying(), w)
	case *types.Pointer:
		return typeWritableRealm(u.Elem(), w)
	case *types.Slice:
		return typeWritableRealm(u.Elem(), w)
	case *types.Map:
		return typeWritableRealm(u.Key(), w) || typeWritableRealm(u.Elem(), w)
	case *types.Chan:
		if u.Dir() == types.RecvOnly {
			return false
		}
		return typeWritableRealm(u.Elem(), w)
	case *types.Array:
		return typeAcceptsRealmOut(u.Elem(), w)
	case *types.Struct:
		for field := range u.Fields() {
			if field.Exported() || field.Pkg() == w.own || field.Embedded() {
				if typeAcceptsRealmOut(field.Type(), w) {
					return true
				}
			}
		}
	case *types.Tuple:
		for v := range u.Variables() {
			if typeAcceptsRealmOut(v.Type(), w) {
				return true
			}
		}
	case *types.TypeParam:
		return typeAcceptsRealmOut(u.Constraint(), w)
	case *types.Union:
		for term := range u.Terms() {
			if typeAcceptsRealmOut(term.Type(), w) {
				return true
			}
		}
	}
	return false
}

// typeWritableRealm reports whether a writable slot of type t (behind a
// pointer, slice, map, or sendable channel) lets code in w.own store a realm
// value into it. Unexported non-embedded fields of foreign structs (such as
// testing.T.cur) cannot be addressed from w.own and are skipped.
func typeWritableRealm(t types.Type, w realmWalk) bool {
	if t == nil || w.write[t] {
		return false
	}
	w.write[t] = true
	switch u := types.Unalias(t).(type) {
	case *types.Named:
		return typeWritableRealm(u.Underlying(), w)
	case *types.Struct:
		for field := range u.Fields() {
			if field.Exported() || field.Pkg() == w.own {
				if typeHoldsRealm(field.Type(), w) {
					return true
				}
			} else if field.Embedded() && typeWritableRealm(field.Type(), w) {
				return true
			}
		}
		return false
	case *types.Array:
		return typeWritableRealm(u.Elem(), w)
	case *types.Pointer:
		return typeWritableRealm(u.Elem(), w)
	case *types.Slice:
		return typeWritableRealm(u.Elem(), w)
	case *types.Map:
		return typeWritableRealm(u.Key(), w) || typeWritableRealm(u.Elem(), w)
	case *types.Chan:
		return typeWritableRealm(u.Elem(), w)
	default:
		return typeHoldsRealm(u, w)
	}
}
