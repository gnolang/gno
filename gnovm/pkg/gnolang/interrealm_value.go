package gnolang

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

// Realm value rule: outside realm a, no value of a's struct or array types
// may appear (variables, fields, parameters, results, expressions, and a
// method value or deferred call that keeps a copy of its receiver); only
// pointers and interfaces reach them. A value is always its holder's.

const holdOutsideRealm = "cannot hold a value of %s outside its realm"

func newRealmValueInfo() *types.Info {
	return &types.Info{
		Types:     map[ast.Expr]types.TypeAndValue{},
		Defs:      map[*ast.Ident]types.Object{},
		Implicits: map[ast.Node]types.Object{},
		Uses:      map[*ast.Ident]types.Object{}, // method values; `cur, x := ...` assigns cur
	}
}

// checkRealmValues reports each value of another realm's struct or array
// type (it lives only in its realm) in files type-checked as own, running in realm pkgPath. A filetest is
// type-checked under its directory's path but runs under its PKGPATH.
func checkRealmValues(fset *token.FileSet, files []*ast.File, info *types.Info, own *types.Package, pkgPath string) []error {
	self := realmSelf{own, pkgPath}
	var errs []error
	reportf := func(pos token.Pos, format string, args ...any) {
		errs = append(errs, types.Error{Fset: fset, Pos: pos, Msg: fmt.Sprintf(format, args...)})
	}
	report := func(pos token.Pos, t types.Type) {
		reportf(pos, holdOutsideRealm+" (use a pointer)", t)
	}
	called := map[ast.Expr]bool{} // the function of each call made where it stands
	for _, f := range files {
		var stack []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			var parent ast.Node
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
			stack = append(stack, n)
			switch x := n.(type) {
			case *ast.FuncType:
				switch parent.(type) {
				case *ast.FuncDecl, *ast.FuncLit:
					// a signature: every parameter and result is a binding
					for _, fl := range []*ast.FieldList{x.Params, x.Results} {
						if fl == nil {
							continue
						}
						for _, fd := range fl.List {
							if t := foreignRealmValue(info.TypeOf(fd.Type), self); t != nil {
								report(fd.Type.Pos(), t)
							}
						}
					}
				}
				stack = stack[:len(stack)-1] // no nil callback for a skipped node
				return false                 // a type expression, or judged above
			case *ast.TypeSpec:
				// own type built on another realm's value type
				if t := foreignRealmValue(info.TypeOf(x.Type), self); t != nil {
					report(x.Name.Pos(), t)
				}
			case *ast.ValueSpec:
				// explicit `var _ victim.S` holds a zero value of another realm's type;
				// non-blank names are already checked via info.Defs below.
				if x.Type != nil {
					for _, name := range x.Names {
						if name.Name == "_" {
							if t := foreignRealmValue(info.TypeOf(x.Type), self); t != nil {
								report(name.Pos(), t)
							}
						}
					}
				}
			case *ast.CaseClause:
				if obj := info.Implicits[x]; obj != nil {
					if t := foreignRealmValue(obj.Type(), self); t != nil {
						report(x.Pos(), t)
					}
				}
			case *ast.CallExpr:
				switch parent.(type) {
				case *ast.DeferStmt, *ast.GoStmt: // evaluates its receiver early
				default:
					called[ast.Unparen(x.Fun)] = true
				}
			case *ast.SelectorExpr:
				// a method value or deferred call keeps a copy of a value receiver
				if t := valueReceiver(x, info, self); t != nil && !called[x] {
					reportf(x.Sel.Pos(), holdOutsideRealm+": method %s keeps a copy of its receiver until called (call it directly, or inside a func literal)", t, x.Sel.Name)
				}
			case *ast.RangeStmt:
				// `for k, v = range x` copies each key and element into existing places
				if x.Tok == token.ASSIGN {
					ts := rangeTypes(info.TypeOf(x.X))
					for i, e := range [2]ast.Expr{x.Key, x.Value} {
						if id, ok := e.(*ast.Ident); e == nil || ok && id.Name == "_" {
							continue
						}
						// a place of that very type is judged as an expression below
						if t := foreignRealmValue(ts[i], self); t != nil && !types.Identical(info.TypeOf(e), ts[i]) {
							report(e.Pos(), t)
						}
					}
				}
			}
			if id, ok := n.(*ast.Ident); ok && id.Name != "_" {
				if v, ok := info.Defs[id].(*types.Var); ok {
					if t := foreignRealmValue(v.Type(), self); t != nil {
						report(id.Pos(), t)
						return true
					}
				}
			}
			if call, ok := n.(*ast.CallExpr); ok && len(call.Args) == 1 && info.Types[call.Fun].IsType() {
				// a conversion to or from another realm's value type (or a
				// pointer to one) reinterprets that realm's data; boxing into
				// an interface holds nothing, so the operand is judged alone.
				to, from := info.TypeOf(call), info.TypeOf(call.Args[0])
				isNil := from != nil && types.Identical(from, types.Typ[types.UntypedNil])
				toIface := to != nil && types.IsInterface(to)
				if from != nil && !isNil && !toIface && !types.Identical(derefType(to), derefType(from)) {
					t := foreignRealmValue(derefType(to), self)
					if t == nil {
						t = foreignRealmValue(derefType(from), self)
					}
					if t != nil {
						report(call.Pos(), t)
						return true
					}
				}
			}
			if call, ok := n.(*ast.CallExpr); ok {
				// new(T) allocates a zero value of T in the caller's realm.
				if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok && id.Name == "new" &&
					info.Types[call.Fun].IsBuiltin() && len(call.Args) == 1 {
					if t := foreignRealmValue(info.TypeOf(call.Args[0]), self); t != nil {
						report(call.Pos(), t)
						return true
					}
				}
				// an argument implicitly converted into another realm's value
				// parameter is a value of that type built here (including named
				// func types and multi-return forwarding f(g())).
				if funT := info.TypeOf(call.Fun); funT != nil {
					if sig, ok := types.Unalias(funT).Underlying().(*types.Signature); ok {
						if len(call.Args) == 1 {
							if tup, isTup := info.TypeOf(call.Args[0]).(*types.Tuple); isTup {
								for i := range tup.Len() {
									pt := paramType(sig, i, call.Ellipsis.IsValid())
									if pt == nil || types.Identical(pt, tup.At(i).Type()) {
										continue
									}
									if t := foreignRealmValue(pt, self); t != nil {
										report(call.Args[0].Pos(), t)
									}
								}
								goto afterCallArgs
							}
						}
						for i, arg := range call.Args {
							pt := paramType(sig, i, call.Ellipsis.IsValid())
							if pt == nil || types.Identical(pt, info.TypeOf(arg)) {
								continue
							}
							if t := foreignRealmValue(pt, self); t != nil {
								report(arg.Pos(), t)
							}
						}
					}
				}
			afterCallArgs:
			}
			if x, ok := n.(ast.Expr); ok {
				tv, ok := info.Types[x]
				if !ok || !tv.IsValue() || exemptRealmValueUse(x, parent, info) {
					return true
				}
				if t := foreignRealmValue(tv.Type, self); t != nil {
					report(x.Pos(), t)
				}
			}
			return true
		})
	}
	return errs
}

// exemptRealmValueUse: reading a field of a temporary, or discarding it.
func exemptRealmValueUse(x ast.Expr, parent ast.Node, info *types.Info) bool {
	switch p := parent.(type) {
	case *ast.SelectorExpr:
		return p.X == x
	case *ast.IndexExpr:
		return p.X == x // the element is judged at the index expression
	case *ast.RangeStmt:
		return p.X == x // bound key/value variables are judged themselves
	case *ast.CallExpr:
		// len(x) / cap(x) only read a length
		if id, ok := ast.Unparen(p.Fun).(*ast.Ident); ok && (id.Name == "len" || id.Name == "cap") {
			return info.Types[p.Fun].IsBuiltin()
		}
	case *ast.ExprStmt, *ast.DeferStmt, *ast.GoStmt:
		return true // a discarded call result
	case *ast.ParenExpr:
		return true // judged at the outer expression
	case *ast.UnaryExpr:
		if p.Op == token.AND {
			// &x takes a pointer to an existing value; &T{} allocates a new value of T.
			_, isLit := ast.Unparen(x).(*ast.CompositeLit)
			return !isLit
		}
	case *ast.CompositeLit:
		return p.Type == x // the type expression itself
	}
	return false
}

// valueReceiver returns the foreign realm type a method selected by x takes by
// value (nil for fields, functions, pointer receivers and interface methods).
func valueReceiver(x *ast.SelectorExpr, info *types.Info, self realmSelf) types.Type {
	fn, ok := info.Uses[x.Sel].(*types.Func)
	if !ok {
		return nil
	}
	recv := fn.Signature().Recv()
	if recv == nil || info.Types[x.X].IsType() {
		return nil // a function, or a method expression (binds no receiver)
	}
	return foreignRealmValue(recv.Type(), self)
}

// rangeTypes are the types a range clause assigns to its key and value.
func rangeTypes(t types.Type) [2]types.Type {
	if t == nil {
		return [2]types.Type{}
	}
	switch u := derefType(t).Underlying().(type) { // only a pointer to an array ranges
	case *types.Array:
		return [2]types.Type{nil, u.Elem()}
	case *types.Slice:
		return [2]types.Type{nil, u.Elem()}
	case *types.Map:
		return [2]types.Type{u.Key(), u.Elem()}
	case *types.Chan:
		return [2]types.Type{u.Elem(), nil}
	}
	return [2]types.Type{} // a string yields ints and runes
}

// realmSelf names the package being checked and the realm it runs in.
type realmSelf struct {
	pkg  *types.Package
	path string
}

// isForeignRealm reports whether pkg is a realm other than self.
func (rs realmSelf) isForeignRealm(pkg *types.Package) bool {
	return pkg != nil && pkg != rs.pkg && pkg.Path() != rs.path && IsRealmPath(pkg.Path())
}

// foreignRealmValue returns the first realm-declared struct/array type that
// t holds by value and that is not declared in self.
func foreignRealmValue(t types.Type, self realmSelf) types.Type {
	return foreignHeld(t, self, false, map[heldKey]bool{})
}

// heldKey is a (type, behindPtr) pair foreignHeld has entered.
type heldKey struct {
	t         types.Type
	behindPtr bool
}

// foreignHeld is foreignRealmValue; behindPtr means t is a pointer's target,
// whose own struct or array value is not held (only what its maps, slices and
// channels hold is). A pair entered before answered nil (the walk stops at the
// first hit), so seen keeps shared and self-containing types linear.
func foreignHeld(t types.Type, self realmSelf, behindPtr bool, seen map[heldKey]bool) types.Type {
	t = types.Unalias(t) // aliases: same verdict whatever gotypesalias says
	k := heldKey{t, behindPtr}
	if seen[k] {
		return nil
	}
	seen[k] = true
	switch u := t.(type) {
	case *types.Named:
		if !self.isForeignRealm(u.Obj().Pkg()) {
			return nil // own or library named types: checked where declared
		}
		switch u.Underlying().(type) {
		case *types.Struct, *types.Array:
			if !behindPtr {
				return u
			}
			return nil
		}
		// a named slice, map, chan or pointer holds what its elements hold
		return foreignHeld(u.Underlying(), self, false, seen)
	case *types.Pointer:
		return foreignHeld(u.Elem(), self, true, seen)
	case *types.Array:
		return foreignHeld(u.Elem(), self, behindPtr, seen)
	case *types.Slice:
		return foreignHeld(u.Elem(), self, false, seen)
	case *types.Map:
		if t := foreignHeld(u.Key(), self, false, seen); t != nil {
			return t
		}
		return foreignHeld(u.Elem(), self, false, seen)
	case *types.Chan:
		return foreignHeld(u.Elem(), self, false, seen)
	case *types.Struct:
		for field := range u.Fields() {
			if !behindPtr && !field.Exported() && self.isForeignRealm(field.Pkg()) {
				return u // an unexported field ties an unnamed struct to its realm
			}
			if ft := foreignHeld(field.Type(), self, behindPtr, seen); ft != nil {
				return ft
			}
		}
	case *types.Tuple: // multi-value results and comma-ok forms
		for v := range u.Variables() {
			if ft := foreignHeld(v.Type(), self, false, seen); ft != nil {
				return ft
			}
		}
	}
	return nil
}

// derefType is the type a pointer (of any named pointer type) points at.
func derefType(t types.Type) types.Type {
	if t == nil {
		return nil
	}
	if p, ok := types.Unalias(t).Underlying().(*types.Pointer); ok {
		return p.Elem()
	}
	return t
}

// paramType is the type argument i is assigned to (nil if unknown).
func paramType(sig *types.Signature, i int, ellipsis bool) types.Type {
	ps := sig.Params()
	n := ps.Len()
	switch {
	case n == 0:
		return nil
	case sig.Variadic() && i >= n-1 && !ellipsis:
		if sl, ok := ps.At(n - 1).Type().(*types.Slice); ok {
			return sl.Elem()
		}
		return nil
	case i < n:
		return ps.At(i).Type()
	}
	return nil
}
