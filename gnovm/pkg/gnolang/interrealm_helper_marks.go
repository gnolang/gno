package gnolang

// Local helpers: a local declared once from a literal written here (or
// `var f T` then one `f = literal`, for recursion) and only ever called never
// travels, so calls through it are not calls by value. Runs after preprocess1:
// a name is keyed by the variable its path resolves to, not its spelling.
// An alias (`f := F` or `var f = pkg.F`, F a declared plain function) held to
// the same rule calls F by name.

type helperKey struct {
	bn   BlockNode
	name Name
}

type helperUse struct {
	defs  int  // := or var declarations of this very variable
	lit   bool // every declaration gives it a function literal
	fn    bool // its one declaration alone gives it a declared function
	bad   bool // used other than as a callee, or assigned
	calls []*CallExpr
	caps  []*FuncLitExpr // literals between its declaring block and a use
	bare  int            // `var f T` declarations without a value
	asg   int            // `f = literal` statements in the declaring block
}

func markLocalHelpers(fn *FileNode) {
	for _, d := range fn.Decls {
		switch d := d.(type) {
		case *FuncDecl:
			markLocalHelpersIn(fn, d)
		case *ValueDecl:
			// A package-level initialiser's literals hold helpers too.
			if !d.Const {
				markLocalHelpersIn(fn, d)
			}
		}
	}
}

func markLocalHelpersIn(fn *FileNode, root Decl) {
	uses := map[helperKey]*helperUse{}
	inPlace := map[*FuncLitExpr]bool{}     // called where written, or crossing
	litOf := map[*FuncLitExpr]*helperUse{} // literal declaring a helper
	// Parameters, receiver and named results are declared without a NameExpr,
	// so a later `:=` reusing one would count as its only declaration: fail closed.
	seedParams := func(bn BlockNode, ft *FuncTypeExpr) {
		for _, fs := range [][]FieldTypeExpr{ft.Params, ft.Results} {
			for _, f := range fs {
				uses[helperKey{bn, f.Name}] = &helperUse{bad: true}
			}
		}
	}
	if fd, ok := root.(*FuncDecl); ok {
		seedParams(fd, &fd.Type)
		if fd.IsMethod {
			uses[helperKey{fd, fd.Recv.Name}] = &helperUse{bad: true}
		}
	}
	TranscribeB(fn, root, func(ns []Node, stack []BlockNode, last BlockNode, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
		if stage != TRANS_ENTER {
			return n, TRANS_CONTINUE
		}
		switch n := n.(type) {
		case *FuncLitExpr:
			ft, _ := n.Type.GetAttribute(ATTR_TYPE_VALUE).(*FuncType)
			_, isCall := ns[len(ns)-1].(*CallExpr)
			inPlace[n] = ft != nil && ft.IsCrossing() || isCall && ftype == TRANS_CALL_FUNC
			seedParams(n, &n.Type)
		case *SwitchStmt:
			// The type-switch variable is declared in each clause without a NameExpr.
			if n.IsTypeSwitch && n.VarName != "" {
				for i := range n.Clauses {
					uses[helperKey{&n.Clauses[i], n.VarName}] = &helperUse{bad: true}
				}
			}
		case *NameExpr:
			if n.Name == blankIdentifier || n.Path.Type != VPBlock {
				return n, TRANS_CONTINUE
			}
			dbn := last.GetBlockNodeForPath(nil, n.Path)
			// Key by the slot the path names: a capture already moved into a
			// literal's block ("~f") must not share a key with an f declared there.
			k := helperKey{dbn, "~?"}
			if names := dbn.GetBlockNames(); int(n.Path.Index) < len(names) {
				k.name = names[n.Path.Index]
			}
			u := uses[k]
			if u == nil {
				u = &helperUse{lit: true, bad: k.name == "~?"} // unknown slot: fail closed
				uses[k] = u
			}
			// Every literal entered since the declaring block captures it.
			eachLitSince(stack, dbn, func(fl *FuncLitExpr) {
				u.caps = append(u.caps, fl)
			})
			if len(ns) == 0 {
				u.bad = true
				break
			}
			switch parent := ns[len(ns)-1].(type) {
			case *CallExpr:
				if ftype == TRANS_CALL_FUNC {
					u.calls = append(u.calls, parent)
				} else {
					u.bad = true
				}
			case *AssignStmt:
				// One plain `f = literal` in the declaring block; any other assignment is bad.
				if ftype == TRANS_ASSIGN_LHS && parent.Op == ASSIGN && last == dbn && len(parent.Lhs) == 1 && len(parent.Rhs) == 1 {
					u.asg++
					u.lit = u.lit && litDef(parent.Rhs[0], u, litOf)
					break
				}
				if ftype != TRANS_ASSIGN_LHS || parent.Op != DEFINE {
					u.bad = true
					break
				}
				u.defs++
				u.lit = u.lit && len(parent.Lhs) == len(parent.Rhs) && litDef(parent.Rhs[index], u, litOf)
				u.fn = len(parent.Lhs) == 1 && len(parent.Rhs) == 1 && declFunc(last, dbn, parent.Rhs[0])
			case *ValueDecl:
				if ftype != TRANS_VAR_NAME || parent.Const {
					u.bad = true
					break
				}
				u.defs++
				if len(parent.Values) == 0 {
					u.bare++
					break
				}
				u.lit = u.lit && len(parent.Values) == len(parent.NameExprs) && litDef(parent.Values[index], u, litOf)
				u.fn = len(parent.NameExprs) == 1 && len(parent.Values) == 1 && declFunc(last, dbn, parent.Values[0])
			default:
				u.bad = true
			}
		}
		return n, TRANS_CONTINUE
	})
	for k, u := range uses {
		if _, isPkg := k.bn.(*PackageNode); isPkg {
			u.bad = true // a package variable may be reassigned anywhere
		}
	}
	// Good: declared once from a literal, only called, and every literal
	// capturing it stays (called in place, crossing, or a good helper's own
	// literal). Propagate badness with a reverse worklist in O(N+E) time.
	good := func(u *helperUse) bool {
		return u.defs == 1 && !u.bad && (u.lit && u.asg == u.bare || u.fn && u.asg == 0 && u.bare == 0)
	}
	var capturedBy map[*helperUse][]*helperUse
	var badQueue []*helperUse
	for _, u := range uses {
		if !good(u) {
			continue
		}
		for _, fl := range u.caps {
			if inPlace[fl] {
				continue
			}
			owner := litOf[fl]
			if owner == nil || !good(owner) {
				u.bad = true
				badQueue = append(badQueue, u)
				break
			}
			if capturedBy == nil {
				capturedBy = make(map[*helperUse][]*helperUse)
			}
			capturedBy[owner] = append(capturedBy[owner], u)
		}
	}
	for len(badQueue) > 0 {
		bad := badQueue[len(badQueue)-1]
		badQueue = badQueue[:len(badQueue)-1]
		for _, dep := range capturedBy[bad] {
			if !dep.bad {
				dep.bad = true
				badQueue = append(badQueue, dep)
			}
		}
	}
	for _, u := range uses {
		if good(u) {
			for _, cx := range u.calls {
				if u.fn {
					cx.SetAttribute(ATTR_NAMED_CALLEE, true) // exactly as calling F by name
				} else {
					cx.SetAttribute(ATTR_LOCAL_HELPER, true)
				}
			}
		}
	}
}

// eachLitSince calls f on each function literal in stack above the block bn,
// innermost first: the literals that capture a name bn declares.
func eachLitSince(stack []BlockNode, bn BlockNode, f func(*FuncLitExpr)) {
	for i := len(stack) - 1; i >= 0 && stack[i] != bn; i-- {
		if fl, ok := stack[i].(*FuncLitExpr); ok {
			f(fl)
		}
	}
}

// litDef records x as the literal declaring u; false if x is not a literal.
func litDef(x Expr, u *helperUse, litOf map[*FuncLitExpr]*helperUse) bool {
	fl, ok := x.(*FuncLitExpr)
	if ok {
		litOf[fl] = u
	}
	return ok
}

// declFunc reports whether x, the value of a local declared in block dbn,
// names a package-level non-crossing function declaration, F or pkg.F: the
// names preprocess marks for a handle (or wrapped in one, in a nested pass).
func declFunc(last, dbn BlockNode, x Expr) bool {
	if _, ok := dbn.(*PackageNode); ok {
		return false // a package variable may be assigned anywhere
	}
	if hx, ok := x.(*FuncHandleExpr); ok {
		x = hx.X
	} else if _, ok := x.GetAttribute(ATTR_FUNC_HANDLE).(Type); !ok {
		return false
	}
	switch x := x.(type) {
	case *NameExpr:
		if x.Path.Type != VPBlock {
			return false
		}
		_, ok := last.GetBlockNodeForPath(nil, x.Path).(*PackageNode)
		return ok
	case *SelectorExpr:
		// pkg.F (a method expression has a field path)
		return x.Path.Type == VPBlock && isPkgExpr(x.X)
	}
	return false
}

// isPkgExpr reports whether x names a package, before or after coda.
func isPkgExpr(x Expr) bool {
	switch x := x.(type) {
	case *NameExpr:
		_, ok := x.GetAttribute(ATTR_PACKAGE_REF).(RefValue)
		return ok
	case *ConstExpr:
		return x.T == gPackageType
	}
	return false
}
