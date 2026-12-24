package gnolang

// gno 0.10: a local func that never travels is scoped without saying so. In
//
//	add := func(i int) { n += i }
//	lib.Each(func(i int) { add(i) })
//
// add is only called, or lent to a scoped parameter, so its literal is checked
// exactly as `var add scoped func(int) = ...` would be. Whatever this pass does
// not recognise keeps its written type, and its literal stays read-only.
//
// `defer add()` holds add as `defer func() { ... }()` holds its literal, so add
// is then checked as that literal is: it may capture no cur and no scoped value
// but another such local.

type scopedVarKey struct {
	vd *ValueDecl
	i  int
}

// inferredScoped lists the literals, and the `var f func(...)` names, to check
// as scoped; the value says whether a deferred call holds it.
type inferredScoped struct {
	lits map[*FuncLitExpr]bool
	vars map[scopedVarKey]bool
}

func inferScopedLocals(store Store, pn *PackageNode, fn *FileNode, root Decl) inferredScoped {
	hu := collectHelperUses(fn, root, func(last BlockNode, cx *CallExpr, i int) bool {
		return lendsToParam(store, last, cx, i)
	})
	good := func(u *helperUse) bool {
		return u.defs == 1 && !u.bad && u.lit && u.asg == u.bare
	}
	for fl, u := range hu.litOf {
		if hu.crossing[fl] { // a crossing literal cannot be scoped
			u.bad = true
		}
	}
	for k, u := range hu.uses {
		if _, ok := k.bn.(*PackageNode); ok { // a package variable is stored
			u.bad = true
		}
		if u.decl != nil && u.decl.Type != nil {
			// A named func type would lose its name.
			// A `mut func` keeps its own rules.
			if ft, ok := u.decl.Type.GetAttribute(ATTR_TYPE_VALUE).(*FuncType); !ok || ft.Mut {
				u.bad = true
			}
		}
	}
	// A scoped value may be captured only by literals that are scoped too.
	for changed := true; changed; {
		changed = false
		for _, u := range hu.uses {
			if !good(u) {
				continue
			}
			for _, fl := range u.caps {
				owner := hu.litOf[fl]
				if hu.crossing[fl] || !hu.inPlace[fl] && !hu.lentLit[fl] && (owner == nil || !good(owner)) {
					u.bad, changed = true, true
					break
				}
			}
		}
	}
	// Whatever a deferred literal or helper captures is held with it.
	for changed := true; changed; {
		changed = false
		for _, u := range hu.uses {
			if u.defd || !good(u) {
				continue
			}
			for _, fl := range u.caps {
				if owner := hu.litOf[fl]; hu.deferred[fl] || owner != nil && owner != u && owner.defd {
					u.defd, changed = true, true
					break
				}
			}
		}
	}
	res := inferredScoped{lits: map[*FuncLitExpr]bool{}, vars: map[scopedVarKey]bool{}}
	for fl, u := range hu.litOf {
		if good(u) {
			res.lits[fl] = u.defd
			if u.decl != nil {
				res.vars[scopedVarKey{u.decl, u.declN}] = u.defd
			}
		}
	}
	return res
}

// varType returns the type name i of vd is checked with, declared as t.
func (is inferredScoped) varType(vd *ValueDecl, i int, t Type) Type {
	ft, ok := t.(*FuncType)
	if _, inferred := is.vars[scopedVarKey{vd, i}]; !ok || ft.Scoped || !inferred {
		return t
	}
	cp := *ft
	cp.Scoped = true
	return &cp
}

// lendsToParam reports whether argument i of cx goes to a scoped parameter.
// However the callee is reached, assertLentParams checks the one entered.
func lendsToParam(store Store, last BlockNode, cx *CallExpr, i int) bool {
	ft, ok := baseOf(evalStaticTypeOfSafe(store, last, cx.Func)).(*FuncType)
	if !ok || ft.IsCrossing() {
		return false
	}
	var pt Type
	if ft.HasVarg() && !cx.Varg && i >= len(ft.Params)-1 {
		pt = ft.Params[len(ft.Params)-1].Type.Elem()
	} else if i < len(ft.Params) && !(ft.HasVarg() && i == len(ft.Params)-1) {
		pt = ft.Params[i].Type
	} else {
		return false
	}
	return pt != gRealmType && IsScopedType(pt)
}
