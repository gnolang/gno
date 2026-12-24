package gnolang

import (
	"fmt"
	"sort"
)

// LendWarning is one `gno lint` warning: a function value that writes the
// realm's package state but sits where the VM will run it read-only.
type LendWarning struct {
	File         string
	Line, Column int
	Msg          string
}

// LentCallbackWarnings checks a preprocessed realm package. It only reads the
// marks preprocess left (ATTR_NONESC_PARAMS, ATTR_NAMED_CALLEE,
// ATTR_LOCAL_HELPER); the run-time rule stays the only enforcement.
func LentCallbackWarnings(store Store, pn *PackageNode) (ws []LendWarning) {
	if pn == nil || pn.FileSet == nil || !IsRealmPath(pn.PkgPath) || shouldCheckInterrealmV3(pn, nil) {
		return nil
	}
	c := &lendLint{store: store, pn: pn, bodies: map[BlockNode]*llBody{}}
	defer func() {
		if r := recover(); r != nil {
			// A lint aid never fails lint: keep what it found, say it stopped short.
			ws = append(c.sorted(), LendWarning{Msg: "the lent-callback check could not finish for this package"})
		}
	}()
	for _, fn := range pn.FileSet.Files {
		if shouldCheckInterrealmV3(pn, fn) {
			continue
		}
		c.collectLocals(fn)
		for _, d := range fn.Decls {
			c.summarize(fn, d)
		}
	}
	c.fixpoint()
	for _, fn := range pn.FileSet.Files {
		if shouldCheckInterrealmV3(pn, fn) {
			continue
		}
		for _, d := range fn.Decls {
			c.place(fn, d)
		}
	}
	return c.sorted()
}

func (c *lendLint) sorted() []LendWarning {
	sort.SliceStable(c.ws, func(i, j int) bool {
		a, b := c.ws[i], c.ws[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Column < b.Column
	})
	return c.ws
}

type llBody struct {
	writes  Name // first package variable written, directly or by a callee
	callees []BlockNode
	recv    bool        // a method that writes through its pointer receiver
	onVars  []llRecvUse // receiver-writing methods called on a package variable
}

type llRecvUse struct {
	method *FuncDecl
	root   Name
}

type lendLint struct {
	store  Store
	pn     *PackageNode
	bodies map[BlockNode]*llBody
	order  []BlockNode // bodies in source order, so output is the same each run
	// Local names whose calls preprocess marked as by name or as a helper,
	// and the one value each was declared with.
	named, helper map[helperKey]bool
	defs          map[helperKey]Expr
	uncalledLit   map[*FuncLitExpr]bool
	ws            []LendWarning
	libWrites     map[*FuncDecl]bool // libRecvWrites' answers
	at            Node               // where to report the node place is looking at
}

func (c *lendLint) body(b BlockNode) *llBody {
	if c.bodies[b] == nil {
		c.bodies[b] = &llBody{}
		c.order = append(c.order, b)
	}
	return c.bodies[b]
}

// localKey keys a block name the way markLocalHelpers does.
func localKey(last BlockNode, nx *NameExpr) (helperKey, bool) {
	if nx.Path.Type != VPBlock || nx.Name == blankIdentifier {
		return helperKey{}, false
	}
	dbn := last.GetBlockNodeForPath(nil, nx.Path)
	switch dbn.(type) {
	case *PackageNode, *FileNode:
		return helperKey{}, false
	}
	names := dbn.GetBlockNames()
	if int(nx.Path.Index) >= len(names) {
		return helperKey{}, false
	}
	name := names[nx.Path.Index]
	// A capture ("~x") keys as the variable it captures, as preprocess marks it.
	if fle, ok := dbn.(*FuncLitExpr); ok && len(name) > 1 && name[0] == '~' {
		for i := range fle.HeapCaptures {
			if cx := &fle.HeapCaptures[i]; cx.Name == name[1:] {
				if parent := fle.GetParentNode(nil); parent != nil {
					return localKey(parent, &NameExpr{Name: cx.Name, Path: cx.Path})
				}
			}
		}
		return helperKey{}, false
	}
	return helperKey{dbn, name}, true
}

func (c *lendLint) collectLocals(fn *FileNode) {
	if c.named == nil {
		c.named, c.helper, c.defs, c.uncalledLit = map[helperKey]bool{}, map[helperKey]bool{}, map[helperKey]Expr{}, map[*FuncLitExpr]bool{}
	}
	for _, d := range fn.Decls {
		TranscribeB(fn, d, func(ns []Node, stack []BlockNode, last BlockNode, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
			if stage != TRANS_ENTER {
				return n, TRANS_CONTINUE
			}
			if fl, ok := n.(*FuncLitExpr); ok && len(ns) > 0 {
				switch p := ns[len(ns)-1].(type) {
				case *ReturnStmt, *CompositeLitExpr, *KeyValueExpr:
					c.uncalledLit[fl] = true
				case *AssignStmt:
					if ftype == TRANS_ASSIGN_RHS && index < len(p.Lhs) {
						if nx, ok := p.Lhs[index].(*NameExpr); ok && nx.Name == blankIdentifier {
							c.uncalledLit[fl] = true
						} else if _, local := func() (helperKey, bool) {
							nx, ok := p.Lhs[index].(*NameExpr)
							if !ok {
								return helperKey{}, false
							}
							return localKey(last, nx)
						}(); !local {
							c.uncalledLit[fl] = true
						}
					}
				case *ValueDecl:
					if ftype == TRANS_VAR_VALUE && index < len(p.NameExprs) {
						if p.NameExprs[index].Name == blankIdentifier {
							c.uncalledLit[fl] = true
						} else if _, local := localKey(last, &p.NameExprs[index]); !local {
							c.uncalledLit[fl] = true
						}
					}
				}
				return n, TRANS_CONTINUE
			}
			nx, ok := n.(*NameExpr)
			if !ok || len(ns) == 0 {
				return n, TRANS_CONTINUE
			}
			k, ok := localKey(last, nx)
			if !ok {
				return n, TRANS_CONTINUE
			}
			switch p := ns[len(ns)-1].(type) {
			case *CallExpr:
				if ftype == TRANS_CALL_FUNC {
					if p.GetAttribute(ATTR_NAMED_CALLEE) == true {
						c.named[k] = true
					}
					if p.GetAttribute(ATTR_LOCAL_HELPER) == true {
						c.helper[k] = true
					}
				}
			case *AssignStmt:
				if ftype == TRANS_ASSIGN_LHS && len(p.Lhs) == len(p.Rhs) {
					c.defs[k] = p.Rhs[index]
				}
			case *ValueDecl:
				if ftype == TRANS_VAR_NAME && len(p.Values) == len(p.NameExprs) {
					c.defs[k] = p.Values[index]
				}
			}
			return n, TRANS_CONTINUE
		})
	}
}

// summarize records, for each function body under d, the first package
// variable it writes and the same-package plain functions it calls by name.
// A nested literal's body counts for every enclosing body too.
func (c *lendLint) summarize(fn *FileNode, d Decl) {
	TranscribeB(fn, d, func(ns []Node, stack []BlockNode, last BlockNode, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
		if stage != TRANS_ENTER {
			return n, TRANS_CONTINUE
		}
		// A crossing literal's writes are its own: called with cross, it may write.
		var encl []BlockNode
	outer:
		for i := len(stack) - 1; i >= 0; i-- {
			switch b := stack[i].(type) {
			case *FuncDecl:
				encl = append(encl, b)
			case *FuncLitExpr:
				encl = append(encl, b)
				if ft, _ := b.Type.GetAttribute(ATTR_TYPE_VALUE).(*FuncType); ft != nil && ft.IsCrossing() {
					break outer
				}
				if c.uncalledLit[b] {
					break outer
				}
			}
		}
		switch n.(type) {
		case *FuncDecl, *FuncLitExpr:
			c.body(n.(BlockNode))
		}
		if len(encl) == 0 {
			return n, TRANS_CONTINUE
		}
		var targets []Expr
		switch n := n.(type) {
		case *AssignStmt:
			if n.Op != DEFINE {
				targets = n.Lhs
			}
		case *IncDecStmt:
			targets = []Expr{n.X}
		case *CallExpr:
			if len(n.Args) > 0 {
				switch uverseName(n.Func) {
				case "delete", "clear", "copy":
					targets = []Expr{n.Args[0]}
				}
			}
			if n.WithCross {
				break
			}
			fd, path := c.calleeDecl(last, n)
			if fd != nil && path == c.pn.PkgPath && !fd.isCrossing() {
				root := c.recvRoot(last, n.Func)
				for _, b := range encl {
					c.body(b).callees = append(c.body(b).callees, fd)
					if root != "" {
						c.body(b).onVars = append(c.body(b).onVars, llRecvUse{fd, root})
					}
				}
			} else if fd != nil && !IsRealmPath(path) && c.libRecvWrites(fd) {
				// A library method writing its receiver, called on this realm's state.
				if sx, ok := n.Func.(*SelectorExpr); ok && methodExprType(sx) == nil {
					targets = append(targets, sx.X)
				}
			}
		}
		for _, t := range targets {
			c.markRecvWrite(stack, last, t)
			if name := c.pkgVarRoot(last, t); name != "" {
				for _, b := range encl {
					if bd := c.body(b); bd.writes == "" {
						bd.writes = name
					}
				}
			}
		}
		return n, TRANS_CONTINUE
	})
}

// libRecvWrites reports whether fd, a library method with a pointer
// receiver, writes through it: directly, or by such a method called on it.
func (c *lendLint) libRecvWrites(fd *FuncDecl) (w bool) {
	if !fd.IsMethod || fd.Body == nil {
		return false
	}
	if _, ptr := fd.Recv.Type.(*StarExpr); !ptr || fd.Recv.Name == "" || fd.Recv.Name == blankIdentifier {
		return false
	}
	if v, ok := c.libWrites[fd]; ok {
		return v
	}
	if c.libWrites == nil {
		c.libWrites = map[*FuncDecl]bool{}
	}
	c.libWrites[fd] = false // a recursive call adds nothing
	defer func() {
		if recover() != nil {
			w = false // a library this check cannot read: no warning
		}
		c.libWrites[fd] = w
	}()
	onRecv := func(last BlockNode, x Expr) bool {
		for {
			switch e := x.(type) {
			case *SelectorExpr:
				x = e.X
			case *IndexExpr:
				x = e.X
			case *StarExpr:
				x = e.X
			case *RefExpr:
				x = e.X
			case *NameExpr:
				k, ok := localKey(last, e)
				return ok && k.bn == fd && k.name == fd.Recv.Name
			default:
				return false
			}
		}
	}
	TranscribeB(fd.GetParentNode(c.store), fd, func(ns []Node, stack []BlockNode, last BlockNode, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
		if stage != TRANS_ENTER || w {
			return n, TRANS_CONTINUE
		}
		var targets []Expr
		switch n := n.(type) {
		case *AssignStmt:
			if n.Op != DEFINE {
				targets = n.Lhs
			}
		case *IncDecStmt:
			targets = []Expr{n.X}
		case *CallExpr:
			if len(n.Args) > 0 {
				switch uverseName(n.Func) {
				case "delete", "clear", "copy":
					targets = []Expr{n.Args[0]}
				}
			}
			if sx, ok := n.Func.(*SelectorExpr); ok && sx.Path.IsMethod() && methodExprType(sx) == nil {
				if cfd, _ := c.declOf(last, sx); cfd != nil && cfd != fd && c.libRecvWrites(cfd) {
					targets = append(targets, sx.X)
				}
			}
		}
		for _, t := range targets {
			if onRecv(last, t) {
				w = true
			}
		}
		return n, TRANS_CONTINUE
	})
	return w
}

func (x *FuncDecl) isCrossing() bool {
	ft, ok := x.Type.GetAttribute(ATTR_TYPE_VALUE).(*FuncType)
	return ok && ft.IsCrossing()
}

func (c *lendLint) fixpoint() {
	for changed := true; changed; {
		changed = false
		for _, b := range c.order {
			bd := c.bodies[b]
			if bd.writes != "" {
				continue
			}
			for _, cb := range bd.callees {
				if w := c.body(cb).writes; w != "" {
					bd.writes, changed = w, true
					break
				}
			}
			for _, u := range bd.onVars {
				if bd.writes == "" && c.body(u.method).recv {
					bd.writes, changed = u.root, true
				}
			}
		}
	}
}

// recvRoot returns the package variable x.M's receiver is rooted at, for a
// method value or call (not a method expression).
func (c *lendLint) recvRoot(last BlockNode, x Expr) Name {
	sx, ok := x.(*SelectorExpr)
	if !ok || !sx.Path.IsMethod() || methodExprType(sx) != nil {
		return ""
	}
	return c.pkgVarRoot(last, sx.X)
}

// markRecvWrite marks the enclosing method when target t is rooted at its
// pointer receiver.
func (c *lendLint) markRecvWrite(stack []BlockNode, last BlockNode, t Expr) {
	var md *FuncDecl
	for i := len(stack) - 1; i >= 0 && md == nil; i-- {
		md, _ = stack[i].(*FuncDecl)
	}
	if md == nil || !md.IsMethod {
		return
	}
	if _, ptr := md.Recv.Type.(*StarExpr); !ptr {
		return
	}
	for {
		switch e := t.(type) {
		case *SelectorExpr:
			t = e.X
		case *IndexExpr:
			t = e.X
		case *StarExpr:
			t = e.X
		case *RefExpr: // &r.f, as preprocess writes a pointer-method receiver
			t = e.X
		case *NameExpr:
			if k, ok := localKey(last, e); ok && k.bn == md && k.name == md.Recv.Name {
				c.body(md).recv = true
			}
			return
		default:
			return
		}
	}
}

// pkgVarRoot returns the package variable of this realm that x, an
// assignment target, is rooted at (through fields, elements, pointers, and
// reference-typed local aliases).
func (c *lendLint) pkgVarRoot(last BlockNode, x Expr) Name {
	return c.pkgVarRootSeen(last, x, nil)
}

func isRefAliasType(t Type) bool {
	if t == nil {
		return false
	}
	switch t.Kind() {
	case PointerKind, SliceKind, MapKind:
		return true
	}
	return false
}

func (c *lendLint) pkgVarRootSeen(last BlockNode, x Expr, seen map[helperKey]bool) Name {
	for {
		switch e := x.(type) {
		case *NameExpr:
			if e.Path.Type != VPBlock || e.Name == blankIdentifier {
				return ""
			}
			switch last.GetBlockNodeForPath(c.store, e.Path).(type) {
			case *PackageNode, *FileNode:
				return e.Name
			}
			// Follow local aliases only when the local is reference-typed
			// (*T, []T, map[K]V) — value copies (struct/array/int) do not
			// mutate package state.
			if k, ok := localKey(last, e); ok && !seen[k] {
				if def := c.defs[k]; def != nil && isRefAliasType(c.staticType(last, e)) {
					if seen == nil {
						seen = map[helperKey]bool{}
					}
					seen[k] = true
					return c.pkgVarRootSeen(last, def, seen)
				}
			}
			return ""
		case *SelectorExpr:
			if c.ownPkgRef(e.X) {
				return e.Sel
			}
			x = e.X
		case *IndexExpr:
			x = e.X
		case *SliceExpr:
			x = e.X
		case *TypeAssertExpr:
			x = e.X
		case *StarExpr:
			x = e.X
		case *RefExpr: // &v, as preprocess writes a pointer-method receiver
			x = e.X
		case *CallExpr:
			// e.g. acc := tree.Get("alice").(*Account)
			if sx, ok := e.Func.(*SelectorExpr); ok && sx.Path.IsMethod() && methodExprType(sx) == nil {
				x = sx.X
				continue
			}
			if len(e.Args) == 1 && convType(e.Func) != nil {
				x = e.Args[0]
				continue
			}
			return ""
		default:
			return ""
		}
	}
}

// foreignLibPkgVar reports whether x is rooted at a package-level variable of
// methodPkg (a foreign /p/ package whose own methods borrow that /p/ realm and
// thus drop the caller's loan).
func (c *lendLint) foreignLibPkgVar(last BlockNode, x Expr, methodPkg string) bool {
	for {
		switch e := x.(type) {
		case *SelectorExpr:
			if p := pkgRefPath(e.X); p != "" {
				return p != c.pn.PkgPath && IsPPackagePath(p) && p == methodPkg
			}
			x = e.X
		case *IndexExpr:
			x = e.X
		case *StarExpr:
			x = e.X
		case *RefExpr:
			x = e.X
		default:
			return false
		}
	}
}

// pkgRefPath returns the package path x refers to, if x is a package.
func pkgRefPath(x Expr) string {
	cx, ok := x.(*ConstExpr)
	if !ok {
		return ""
	}
	switch v := cx.V.(type) {
	case RefValue:
		return v.PkgPath
	case *PackageValue:
		return v.PkgPath
	}
	return ""
}

func (c *lendLint) ownPkgRef(x Expr) bool {
	p := pkgRefPath(x)
	return p != "" && p == c.pn.PkgPath
}

func (c *lendLint) pkgNode(path string) *PackageNode {
	if path == c.pn.PkgPath {
		return c.pn
	}
	pn, _ := c.store.GetBlockNode(PackageNodeLocation(path)).(*PackageNode)
	return pn
}

// topFuncDecl returns the non-method function declared as name in path.
func (c *lendLint) topFuncDecl(path string, name Name) *FuncDecl {
	pn := c.pkgNode(path)
	if pn == nil || pn.FileSet == nil {
		return nil
	}
	_, d, ok := pn.FileSet.GetDeclForSafe(name)
	if !ok || d == nil {
		return nil
	}
	fd, _ := (*d).(*FuncDecl)
	if fd != nil && fd.IsMethod {
		return nil
	}
	return fd
}

func (c *lendLint) staticType(last BlockNode, x Expr) (t Type) {
	defer func() {
		if recover() != nil {
			t = nil
		}
	}()
	if ct := convType(x); ct != nil {
		return ct // a type: method expression T.M
	}
	// Inside a literal a package name reads as pkgref.name.
	if sx, ok := x.(*SelectorExpr); ok && pkgRefPath(sx.X) != "" {
		if pn := c.pkgNode(pkgRefPath(sx.X)); pn != nil {
			return pn.GetStaticTypeOf(c.store, sx.Sel)
		}
	}
	return evalStaticTypeOf(c.store, last, x)
}

// declOf resolves x, a callee or a function used as a value, to the
// function declaration it names and that declaration's package path.
func (c *lendLint) declOf(last BlockNode, x Expr) (*FuncDecl, string) {
	switch e := x.(type) {
	case *FuncHandleExpr:
		return c.declOf(last, e.X)
	case *ConstExpr:
		if fv, ok := e.V.(*FuncValue); ok && fv.PkgPath != uversePkgPath {
			fd, _ := fv.GetSource(c.store).(*FuncDecl)
			return fd, fv.PkgPath
		}
	case *NameExpr:
		if e.Path.Type != VPBlock {
			return nil, ""
		}
		if bn := last.GetBlockNodeForPath(c.store, e.Path); bn != nil {
			if pn, ok := bn.(*PackageNode); ok || isFileNode(bn) {
				if !ok {
					pn = packageOf(bn)
				}
				return c.topFuncDecl(pn.PkgPath, e.Name), pn.PkgPath
			}
		}
		// A local bound once to a declared function, called by name.
		if k, ok := localKey(last, e); ok && c.named[k] && c.defs[k] != nil {
			return c.declOf(last, c.defs[k])
		}
	case *SelectorExpr:
		if p := pkgRefPath(e.X); p != "" {
			return c.topFuncDecl(p, e.Sel), p
		}
		if dt := methodExprType(e); dt != nil {
			return c.methodDecl(dt, e.Sel)
		}
		if !e.Path.IsMethod() || e.Path.Type == VPInterface || e.Path.Type == VPDerefInterface || e.Path.Depth > 1 {
			return nil, ""
		}
		t := c.staticType(last, e.X)
		if pt, ok := t.(*PointerType); ok {
			t = pt.Elt
		}
		if dt, ok := t.(*DeclaredType); ok {
			return c.methodDecl(dt, e.Sel)
		}
	}
	return nil, ""
}

func (c *lendLint) methodDecl(dt *DeclaredType, sel Name) (*FuncDecl, string) {
	for _, mv := range dt.Canonical().Methods {
		if fv, ok := mv.V.(*FuncValue); ok && fv.Name == sel {
			fd, _ := fv.GetSource(c.store).(*FuncDecl)
			return fd, dt.PkgPath
		}
	}
	return nil, ""
}

// methodExprType returns T for a method expression T.M or (*T).M.
func methodExprType(sx *SelectorExpr) *DeclaredType {
	x := sx.X
	if st, ok := x.(*StarExpr); ok {
		x = st.X
	}
	dt, _ := convType(x).(*DeclaredType)
	return dt
}

// uverseName names the builtin x refers to; preprocess makes most a constant.
func uverseName(x Expr) Name {
	switch e := x.(type) {
	case *NameExpr:
		if e.Path.Type == VPUverse {
			return e.Name
		}
	case *ConstExpr:
		if fv, ok := e.V.(*FuncValue); ok && fv.PkgPath == uversePkgPath {
			return fv.Name
		}
	}
	return ""
}

func parentOf(ns []Node) Node {
	if len(ns) == 0 {
		return nil
	}
	return ns[len(ns)-1]
}

func isFileNode(bn BlockNode) bool {
	_, ok := bn.(*FileNode)
	return ok
}

func (c *lendLint) calleeDecl(last BlockNode, cx *CallExpr) (*FuncDecl, string) {
	return c.declOf(last, cx.Func)
}

// Why a function value runs read-only where it sits, and the fix to name.
const (
	llStored    = "it is kept to be called later, so it runs read-only (call it where it is written, pass it in place to a function called by name, or make it func(cur realm) and call it with cross)"
	llReturned  = "it is returned, so it runs read-only (make it func(cur realm) and call it with cross)"
	llDeferred  = "it is the argument of a deferred call, so it runs read-only (defer a literal that makes the call, or make it func(cur realm))"
	llVariadic  = "it goes in a variadic list, so it runs read-only (pass it as a plain parameter, or make it func(cur realm))"
	llNotNamed  = "the function it is passed to is not called by name, so it runs read-only (call a declared function by name, or make it func(cur realm))"
	llOther     = "it is passed to another realm, so it runs read-only (make it func(cur realm) and call it with cross)"
	llCrossing  = "it is passed to a crossing call, so it runs read-only (pass it to a plain function, or make it func(cur realm) and call it with cross)"
	llEscaping  = "the function it is passed to keeps it or hands it on, so it runs read-only (pass it to a function that only calls it, or make it func(cur realm))"
	llValue     = "it is used as a value, so it runs read-only (call it by name, or make it func(cur realm) and call it with cross)"
	llOtherSpot = "it is not passed in place to a function called by name, so it runs read-only (call it where it is written, or make it func(cur realm))"
)

func (c *lendLint) warn(fn *FileNode, n Node, what string, w Name, why string) {
	if c.at != nil {
		n = c.at
	}
	c.ws = append(c.ws, LendWarning{
		File:   fn.FileName,
		Line:   n.GetLine(),
		Column: n.GetColumn(),
		Msg:    fmt.Sprintf("%s writes %s but %s", what, w, why),
	})
}

// place flags each writing literal or declared-function value that the VM
// will run read-only where it sits.
func (c *lendLint) place(fn *FileNode, d Decl) {
	TranscribeB(fn, d, func(ns []Node, stack []BlockNode, last BlockNode, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
		if stage != TRANS_ENTER {
			return n, TRANS_CONTINUE
		}
		c.at = nil
		// A split `var a, b = x, y` keeps positions on its names only.
		if vd, ok := parentOf(ns).(*ValueDecl); ok && ftype == TRANS_VAR_VALUE && index < len(vd.NameExprs) && n.GetLine() < vd.NameExprs[index].GetLine() {
			c.at = &vd.NameExprs[index]
		}
		switch n := n.(type) {
		case *FuncLitExpr:
			ft, _ := n.Type.GetAttribute(ATTR_TYPE_VALUE).(*FuncType)
			if ft != nil && ft.IsCrossing() {
				return n, TRANS_CONTINUE
			}
			w := c.body(n).writes
			if w == "" {
				return n, TRANS_CONTINUE
			}
			if why := c.litPlace(ns, last, ftype, index); why != "" {
				c.warn(fn, n, "this function", w, why)
			}
		case *FuncHandleExpr:
			// A declared function or method expression used as a value.
			fd, path := c.declOf(last, n)
			if fd == nil || path != c.pn.PkgPath || fd.isCrossing() {
				break
			}
			w := c.body(fd).writes
			if w == "" && c.body(fd).recv {
				w = c.recvRoot(last, n)
			}
			if w == "" || c.aliasDef(ns, last, ftype, index) {
				break
			}
			c.warn(fn, n, string(fd.Name), w, llValue)
		case *SelectorExpr:
			// A method value or method expression of this realm's type (not called here).
			if len(ns) == 0 || !n.Path.IsMethod() || n.Path.Type == VPInterface || n.Path.Type == VPDerefInterface {
				break
			}
			if cx, ok := ns[len(ns)-1].(*CallExpr); ok && ftype == TRANS_CALL_FUNC && cx != nil {
				break
			}
			if _, ok := ns[len(ns)-1].(*FuncHandleExpr); ok {
				break
			}
			fd, path := c.declOf(last, n)
			if fd == nil || path != c.pn.PkgPath || fd.isCrossing() {
				break
			}
			w := c.body(fd).writes
			if w == "" && c.body(fd).recv {
				w = c.recvRoot(last, n)
			}
			if w == "" || c.aliasDef(ns, last, ftype, index) {
				break
			}
			c.warn(fn, n, string(fd.Name), w, llValue)
		}
		return n, TRANS_CONTINUE
	})
}

// aliasDef reports whether the node sits as the value declaring a local that
// preprocess marked as called by name (`f := F`, only ever called).
func (c *lendLint) aliasDef(ns []Node, last BlockNode, ftype TransField, index int) bool {
	k, ok := c.declaredLocal(ns, last, ftype, index)
	return ok && c.named[k]
}

// declaredLocal returns the local whose declaration or assignment has the
// node as its value.
func (c *lendLint) declaredLocal(ns []Node, last BlockNode, ftype TransField, index int) (helperKey, bool) {
	if len(ns) == 0 {
		return helperKey{}, false
	}
	switch p := ns[len(ns)-1].(type) {
	case *AssignStmt:
		if ftype == TRANS_ASSIGN_RHS && len(p.Lhs) == len(p.Rhs) {
			if nx, ok := p.Lhs[index].(*NameExpr); ok {
				return localKey(last, nx)
			}
		}
	case *ValueDecl:
		if ftype == TRANS_VAR_VALUE && len(p.NameExprs) == len(p.Values) {
			return localKey(last, &p.NameExprs[index])
		}
	}
	return helperKey{}, false
}

// litPlace returns "" when a literal written here may write (called where
// written, a local helper, or lent in place), else why it runs read-only.
func (c *lendLint) litPlace(ns []Node, last BlockNode, ftype TransField, index int) string {
	if len(ns) == 0 {
		return llStored
	}
	parent := ns[len(ns)-1]
	switch p := parent.(type) {
	case *CallExpr:
		if ftype == TRANS_CALL_FUNC {
			return ""
		}
	case *AssignStmt, *ValueDecl:
		if k, ok := c.declaredLocal(ns, last, ftype, index); ok && c.helper[k] {
			return ""
		}
		return llStored
	case *ReturnStmt:
		return llReturned
	default:
		_ = p
		return llStored
	}
	// Strip one or more conversions to named func types.
	cx := parent.(*CallExpr)
	for {
		ct := convType(cx.Func)
		if ct == nil {
			break
		}
		if ct.Kind() != FuncKind || len(ns) < 2 {
			return llStored
		}
		gp, ok := ns[len(ns)-2].(*CallExpr)
		if !ok {
			return llStored
		}
		found := false
		for i, a := range gp.Args {
			if a == cx {
				ftype, index, found = TRANS_CALL_ARG, i, true
			}
		}
		if !found {
			return llStored
		}
		ns, cx = ns[:len(ns)-1], gp
	}
	if _, ok := cx.Func.(*IndexExpr); ok && cx.GetAttribute(ATTR_NAMED_CALLEE) == true {
		return "" // a library table entry called in place: decided at run time
	}
	if !lendPlace(ns, ftype, index) {
		if ftype != TRANS_CALL_ARG {
			return llOtherSpot
		}
		if uverseName(cx.Func) == "append" {
			return llStored
		}
		if cx.Varg && index == len(cx.Args)-1 {
			return llVariadic
		}
		if len(ns) > 1 {
			if _, ok := ns[len(ns)-2].(*DeferStmt); ok {
				return llDeferred
			}
		}
		return llNotNamed
	}
	if cx.WithCross {
		if fd, cpath := c.calleeDecl(last, cx); fd != nil && cpath != c.pn.PkgPath && IsRealmPath(cpath) {
			return llOther
		}
		return llCrossing // a new crossing call: the loan does not reach it
	}
	if sx, ok := cx.Func.(*SelectorExpr); ok && (sx.Path.Type == VPInterface || sx.Path.Type == VPDerefInterface) {
		return "" // interface method: decided at run time
	}
	if nx, ok := cx.Func.(*NameExpr); ok {
		if _, local := localKey(last, nx); local && cx.GetAttribute(ATTR_NAMED_CALLEE) != true {
			return llNotNamed // a local, a parameter or a helper literal: never a lending callee
		}
	}
	fd, cpath := c.calleeDecl(last, cx)
	if fd == nil {
		if calledByValue(cx) && c.pkgVarRoot(last, cx.Func) != "" {
			return llNotNamed // reached through a package variable: runs read-only
		}
		return "" // not resolved here: decided at run time
	}
	if cpath != c.pn.PkgPath && IsRealmPath(cpath) {
		return llOther
	}
	if cpath != c.pn.PkgPath && !IsRealmPath(cpath) {
		if sx, ok := cx.Func.(*SelectorExpr); ok && sx.Path.IsMethod() && methodExprType(sx) == nil && c.foreignLibPkgVar(last, sx.X, cpath) {
			return llOther
		}
	}
	if cpath != c.pn.PkgPath && cx.GetAttribute(ATTR_NAMED_CALLEE) != true {
		_, isConst := cx.Func.(*ConstExpr)
		sx, isSel := cx.Func.(*SelectorExpr)
		if !isConst && !(isSel && sx.Path.IsMethod()) {
			return llNotNamed
		}
	}
	pi := index
	if sx, ok := cx.Func.(*SelectorExpr); ok {
		_, isType := c.staticType(last, sx.X).(*TypeType)
		if methodExprType(sx) != nil || sx.Path.IsMethod() && (isType || convType(sx.X) != nil) {
			pi = index - 1 // method expression: the receiver is an argument
		}
	}
	nonesc, _ := fd.GetAttribute(ATTR_NONESC_PARAMS).([]bool)
	if ft, ok := fd.Type.GetAttribute(ATTR_TYPE_VALUE).(*FuncType); ok && ft.HasVarg() && pi >= len(ft.Params)-1 {
		return llVariadic
	}
	if pi < 0 || pi >= len(nonesc) || !nonesc[pi] {
		return llEscaping
	}
	return ""
}
