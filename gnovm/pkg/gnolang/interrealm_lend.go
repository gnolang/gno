package gnolang

import "strings"

// Loans: a function literal written in
// place as the argument for a parameter its callee only calls or passes on to
// another such parameter writes as its maker while that call's frame is live.

// lendTok marks one frame that received a lent literal and lists the
// literals lent to it: their loans end when the frame is popped.
type lendTok struct{ lent []*FuncValue }

// lendArgsHook, when set by a test, runs after each lendArgs.
var lendArgsHook func(m *Machine)

// lendTag is a lent literal's loan, kept in Machine.lends only: a copy of
// the value has none, and nothing stores, encodes or hashes it.
type lendTag struct {
	tok      *lendTok
	depth    int // index in m.Frames of the frame holding tok
	realm    *Realm
	crossing *crossingCall
}

// markNonEscParams sets ATTR_NONESC_PARAMS on each FuncDecl: per parameter,
// true when every use is a call of it or a plain (not deferred) argument of a
// call that is no builtin or non-func conversion, possibly inside a literal used
// so. An interface parameter may also be type-switched into variables held to
// the same rule, or asserted and called at once.
func markNonEscParams(fn *FileNode) {
	for _, d := range fn.Decls {
		fd, ok := d.(*FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		// Tracked variables: the parameters, then each type-switch variable over one.
		vars := map[helperKey]int{}
		for i, p := range fd.Type.Params {
			if p.Name != "" && p.Name != blankIdentifier {
				vars[helperKey{fd, p.Name}] = i
			}
		}
		res := make([]bool, len(fd.Type.Params))
		if len(vars) == 0 {
			fd.SetAttribute(ATTR_NONESC_PARAMS, res)
			continue
		}
		bad := map[int]bool{}
		inPlace := map[*FuncLitExpr]bool{}
		defSkip := map[*NameExpr]bool{}
		defs := localDefs(fn, fd)
		TranscribeB(fn, fd, func(ns []Node, stack []BlockNode, last BlockNode, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
			if stage != TRANS_ENTER {
				return n, TRANS_CONTINUE
			}
			switch n := n.(type) {
			case *FuncLitExpr:
				inPlace[n] = len(ns) > 0 && (lendPlace(ns, ftype, index) || funcConvLendPlace(ns, ftype))
			case *NameExpr:
				if defSkip[n] {
					break
				}
				if n.Path.Type != VPBlock {
					break
				}
				bn := last.GetBlockNodeForPath(nil, n.Path)
				pi, ok := vars[helperKey{bn, captureName(bn, n)}]
				if !ok {
					break
				}
				if len(ns) == 0 {
					bad[pi] = true
					break
				}
				if fl, isLit := ns[len(ns)-1].(*FuncLitExpr); isLit && ftype == TRANS_FUNCLIT_HEAP_CAPTURE {
					// A capture: fl's body uses it as "~name", judged as the parameter.
					vars[helperKey{fl, "~" + n.Name}] = pi
					if !inPlace[fl] {
						bad[pi] = true
					}
				} else if !lendUse(ns, last, ftype, index, vars, defSkip, defs, pi) {
					bad[pi] = true
					break
				}
				eachLitSince(stack, bn, func(fl *FuncLitExpr) {
					if !inPlace[fl] {
						bad[pi] = true
					}
				})
			}
			return n, TRANS_CONTINUE
		})
		for _, i := range vars {
			res[i] = !bad[i]
		}
		fd.SetAttribute(ATTR_NONESC_PARAMS, res)
	}
}

// localDefs counts, per block and name, the declarations in fd: parameters,
// results, receiver, var, :=, range and type-switch variables, also in literals.
func localDefs(fn *FileNode, fd *FuncDecl) map[helperKey]int {
	defs := map[helperKey]int{}
	fields := func(bn BlockNode, fs ...[]FieldTypeExpr) {
		for _, l := range fs {
			for _, f := range l {
				defs[helperKey{bn, f.Name}]++
			}
		}
	}
	fields(fd, []FieldTypeExpr{fd.Recv}, fd.Type.Params, fd.Type.Results)
	name := func(last BlockNode, x Expr) {
		if nx, ok := x.(*NameExpr); ok && nx.Path.Type == VPBlock && nx.Path.Depth > 0 {
			defs[helperKey{last.GetBlockNodeForPath(nil, nx.Path), nx.Name}]++
		}
	}
	TranscribeB(fn, fd, func(ns []Node, stack []BlockNode, last BlockNode, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
		if stage != TRANS_ENTER {
			return n, TRANS_CONTINUE
		}
		switch n := n.(type) {
		case *FuncLitExpr:
			fields(n, n.Type.Params, n.Type.Results)
		case *AssignStmt:
			if n.Op == DEFINE {
				for _, x := range n.Lhs {
					name(last, x)
				}
			}
		case *ValueDecl:
			for i := range n.NameExprs {
				name(last, &n.NameExprs[i])
			}
		case *RangeStmt:
			if n.Op == DEFINE {
				name(n, n.Key)
				name(n, n.Value)
			}
		case *SwitchStmt:
			for i := range n.Clauses {
				defs[helperKey{&n.Clauses[i], n.VarName}]++
			}
		}
		return n, TRANS_CONTINUE
	})
	return defs
}

// captureName is the block name n refers to in bn when it is a literal's
// capture ("~x"), else n.Name.
func captureName(bn BlockNode, n *NameExpr) Name {
	if _, ok := bn.(*FuncLitExpr); ok {
		if names := bn.GetBlockNames(); int(n.Path.Index) < len(names) && strings.HasPrefix(string(names[n.Path.Index]), "~") {
			return names[n.Path.Index]
		}
	}
	return n.Name
}

// lendUse reports whether a tracked variable of parameter pi, whose parent is
// ns[len(ns)-1], is used where a lent value may be: a lend place, a func-type
// conversion in one, the subject of a type switch (its variable is then
// tracked too), or asserted and called at once. Any other use escapes.
func lendUse(ns []Node, last BlockNode, ftype TransField, index int, vars map[helperKey]int, defSkip map[*NameExpr]bool, defs map[helperKey]int, pi int) bool {
	if lendPlace(ns, ftype, index) {
		return true
	}
	switch p := ns[len(ns)-1].(type) {
	case *CallExpr:
		return funcConvLendPlace(ns, ftype)
	case *SwitchStmt:
		if ftype != TRANS_SWITCH_X || !p.IsTypeSwitch {
			return false
		}
		if p.VarName != "" && p.VarName != blankIdentifier {
			for i := range p.Clauses {
				vars[helperKey{&p.Clauses[i], p.VarName}] = pi
			}
		}
		return true
	case *TypeAssertExpr:
		if ftype != TRANS_TYPEASSERT_X || len(ns) < 2 {
			return false
		}
		if !p.HasOK {
			cx, ok := ns[len(ns)-2].(*CallExpr)
			return ok && cx.Func == p
		}
		// Comma-ok type assertion defining a fresh local variable:
		// `fn, ok := cb.(func())`. Require a brand-new variable (never a
		// re-used local or named return) and track `fn` under the same
		// non-escaping rules as `cb`.
		as, ok := ns[len(ns)-2].(*AssignStmt)
		if !ok || as.Op != DEFINE || len(as.Lhs) != 2 || len(as.Rhs) != 1 || as.Rhs[0] != p {
			return false
		}
		lhs0, ok := as.Lhs[0].(*NameExpr)
		if !ok || lhs0.Name == "" || lhs0.Name == blankIdentifier {
			return false
		}
		if lhs0.Type != NameExprTypeDefine && lhs0.Type != NameExprTypeHeapDefine {
			return false
		}
		if lhs0.Path.Type != VPBlock {
			return false
		}
		lbn := last.GetBlockNodeForPath(nil, lhs0.Path)
		if defs[helperKey{lbn, lhs0.Name}] != 1 {
			return false // redeclared, a parameter or a named result: may escape unseen
		}
		vars[helperKey{lbn, lhs0.Name}] = pi
		defSkip[lhs0] = true
		return true
	case *BinaryExpr:
		// A func value compares only against nil; reading its nil-ness neither
		// moves nor stores it, so `if fn != nil { fn() }` keeps the loan.
		return p.Op == EQL || p.Op == NEQ
	}
	return false
}

// funcConvLendPlace reports whether the node whose parent is ns[len(ns)-1] is
// the operand of one or more nested func-type conversions T2(T1(x)) (the same
// value, retyped) whose outermost conversion sits in a lend place.
func funcConvLendPlace(ns []Node, ftype TransField) bool {
	if ftype != TRANS_CALL_ARG {
		return false
	}
	for i := len(ns) - 1; i >= 1; i-- {
		p, ok := ns[i].(*CallExpr)
		if !ok || len(p.Args) != 1 {
			return false
		}
		if ct := convType(p.Func); ct == nil || ct.Kind() != FuncKind {
			return false
		}
		if lendPlaceOf(ns[:i], p) {
			return true
		}
		gp, ok := ns[i-1].(*CallExpr)
		if !ok || len(gp.Args) != 1 || gp.Args[0] != p {
			return false
		}
	}
	return false
}

// convType returns the type x names when x is a conversion's callee, else nil.
func convType(x Expr) Type {
	switch fx := x.(type) {
	case *constTypeExpr:
		return fx.Type
	case *ConstExpr:
		if tv, ok := fx.V.(TypeValue); ok {
			return tv.Type
		}
	}
	return nil
}

// lendPlaceOf is lendPlace for x, a child of ns[len(ns)-1].
func lendPlaceOf(ns []Node, x Expr) bool {
	cx, ok := ns[len(ns)-1].(*CallExpr)
	if !ok {
		return false
	}
	if cx.Func == x {
		return lendPlace(ns, TRANS_CALL_FUNC, 0)
	}
	for i, a := range cx.Args {
		if a == x {
			return lendPlace(ns, TRANS_CALL_ARG, i)
		}
	}
	return false
}

// lendPlace reports whether the node whose parent is ns[len(ns)-1] sits where
// a lent value may: called (if callee is allowed) or a plain call argument.
func lendPlace(ns []Node, ftype TransField, index int) bool {
	cx, ok := ns[len(ns)-1].(*CallExpr)
	if !ok {
		return false
	}
	if ftype == TRANS_CALL_FUNC {
		return true
	}
	if ftype != TRANS_CALL_ARG || (cx.Varg && index == len(cx.Args)-1) {
		return false
	}
	if len(ns) > 1 {
		if _, ok := ns[len(ns)-2].(*DeferStmt); ok && uverseName(cx.Func) != "revive" {
			return false
		}
	}
	switch fx := cx.Func.(type) {
	case *NameExpr, *SelectorExpr:
		return true
	case *ConstExpr:
		fv, ok := fx.V.(*FuncValue)
		return ok && (fv.PkgPath != uversePkgPath || fv.Name == "revive")
	}
	return false
}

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

// lendArgs runs in doOpCall once the callee's arguments are copied: a literal
// written in place for a non-escaping parameter is lent to this frame; a lent
// value handed to any other parameter loses its loan, and so does a lent value
// captured by a function argument that is not lent.
func (m *Machine) lendArgs(fr *Frame, fs BlockNode, args []TypedValue) {
	cx, _ := fr.Source.(*CallExpr)
	var nonesc []bool
	if fd, ok := fs.(*FuncDecl); ok {
		nonesc, _ = fd.GetAttribute(ATTR_NONESC_PARAMS).([]bool)
	}
	isRevive := fr.Func != nil && fr.Func.PkgPath == uversePkgPath && fr.Func.Name == "revive"
	off := len(args) - len(nonesc)
	var cargs []Expr
	if cx != nil {
		cargs = cx.Args
	}
	// A bound receiver is in args but not in cx.Args; a method expression's
	// receiver is in both; a variadic slot is a slice, never a FuncValue.
	coff := 0
	if fr.Receiver.IsDefined() {
		coff = 1
	}
	for i := range args {
		if sv, ok := args[i].V.(*SliceValue); ok {
			if sliceMayHoldFunc(args[i].T) {
				m.dropSliceLends(sv) // a variadic element escapes like a stored value
			}
			continue
		}
		afv, ok := args[i].V.(*FuncValue)
		if !ok {
			continue
		}
		pi := i - off
		okParam := (nonesc != nil && pi >= 0 && pi < len(nonesc) && nonesc[pi]) || (isRevive && i == 0)
		if m.lends[afv] != nil {
			if !okParam {
				m.dropLend(afv)
			}
			continue
		}
		ci := i - coff
		lit := false
		if ci >= 0 && ci < len(cargs) {
			lit = isLitArg(cargs[ci])
		}
		if !okParam || !lit || fr.LastViewOnly || fr.LastRealm == nil ||
			fr.WithCross || m.viewOnly || m.Realm != fr.LastRealm {
			m.dropCapturedLends(afv)
			continue
		}
		if fr.lendTok == nil {
			fr.lendTok = &lendTok{}
		}
		if m.lends == nil {
			m.lends = map[*FuncValue]*lendTag{}
		}
		m.lends[afv] = &lendTag{tok: fr.lendTok, depth: len(m.Frames) - 1, realm: fr.LastRealm, crossing: fr.LastCrossing}
		fr.lendTok.lent = append(fr.lendTok.lent, afv)
	}
	if lendArgsHook != nil {
		lendArgsHook(m)
	}
}

// truncateFrames pops m.Frames[k:], ending their loans first: every frame
// pop goes through here so none can keep a loan alive.
func (m *Machine) truncateFrames(k int) {
	m.dropFrameLends(k)
	m.Frames = m.Frames[:k]
}

// dropFrameLends ends the loans of frames m.Frames[from:], about to be popped
// (return, panic, goto): m.lends holds only loans of live frames.
func (m *Machine) dropFrameLends(from int) {
	if len(m.lends) == 0 {
		return
	}
	for i := from; i < len(m.Frames); i++ {
		tok := m.Frames[i].lendTok
		if tok == nil {
			continue
		}
		for _, fv := range tok.lent {
			if l := m.lends[fv]; l != nil && l.tok == tok {
				delete(m.lends, fv)
			}
		}
	}
}

// dropLend ends fv's own loan and those of everything it reaches by captures.
func (m *Machine) dropLend(fv *FuncValue) {
	delete(m.lends, fv)
	m.dropCapturedLends(fv)
}

// dropCapturedLends ends the loan of every lent value fv reaches through
// captures, at any depth: a value that escapes carries all of them with it.
func (m *Machine) dropCapturedLends(fv *FuncValue) {
	if len(m.lends) == 0 || fv.GetIsReal() {
		return
	}
	m.walkCaptures(fv, map[*FuncValue]bool{fv: true})
}

// walkCaptures is dropCapturedLends' walk, skipping values already in seen.
// Stored objects are skipped, loaded or not, so the gas charged never depends
// on what the store has loaded; a loan is only ever made on a fresh literal.
func (m *Machine) walkCaptures(fv *FuncValue, seen map[*FuncValue]bool) {
	todo := []*FuncValue{fv}
	for len(todo) > 0 && len(m.lends) > 0 {
		cur := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		m.incrCPU(OpCPUSlopeMapLit + OpCPUSlopeCallCapture*int64(len(cur.Captures))) // per value and capture
		for i := range cur.Captures {
			hiv, ok := cur.Captures[i].V.(*HeapItemValue)
			if !ok || hiv.GetIsReal() {
				continue
			}
			if cfv, ok := hiv.Value.V.(*FuncValue); ok && !cfv.GetIsReal() && !seen[cfv] {
				seen[cfv] = true
				delete(m.lends, cfv)
				todo = append(todo, cfv)
			}
		}
	}
}

// lendLive reports whether fv is a lent literal whose loan still holds: the
// frame it was lent to is live, and its maker's realm is writing, uncrossed.
func (m *Machine) lendLive(fv *FuncValue) bool {
	return m.lendLiveAs(fv, m.Realm, m.viewOnly)
}

// lendLiveAs is lendLive as if the machine ran as realm with viewOnly.
func (m *Machine) lendLiveAs(fv *FuncValue, realm *Realm, viewOnly bool) bool {
	l := m.lends[fv]
	return l != nil && !viewOnly && realm != nil && realm == l.realm &&
		m.curCrossing == l.crossing && l.depth < len(m.Frames) &&
		m.Frames[l.depth].lendTok == l.tok
}

// isLitArg reports whether x is a function literal, possibly converted one or
// more times, explicitly or by preprocess.
func isLitArg(x Expr) bool {
	for {
		cx, ok := x.(*CallExpr)
		if !ok || len(cx.Args) != 1 || convType(cx.Func) == nil {
			break
		}
		x = cx.Args[0]
	}
	_, ok := x.(*FuncLitExpr)
	return ok
}

// sliceMayHoldFunc reports whether a slice of type t may have a *FuncValue
// element: only a func or interface element type allows one. A type it
// cannot read answers true, so the walk runs.
func sliceMayHoldFunc(t Type) bool {
	st, ok := baseOf(t).(*SliceType)
	if !ok || st.Elt == nil {
		return true
	}
	switch baseOf(st.Elt).(type) {
	case PrimitiveType, *PointerType, *ArrayType, *SliceType, *StructType, *MapType, *ChanType:
		return false
	}
	return true
}

// dropSliceLends ends the loan of every lent value held in sv's elements.
// While a loan is live each element walked is paid for, and a func element
// with captures also as a value of the shared walk (seen-set entry, captures).
func (m *Machine) dropSliceLends(sv *SliceValue) {
	if len(m.lends) == 0 || sv.Base == nil {
		return
	}
	av, ok := sv.Base.(*ArrayValue)
	if !ok || av.GetIsReal() {
		return // stored: skipped (see walkCaptures)
	}
	end := min(sv.Offset+sv.Length, len(av.List))
	if end <= sv.Offset {
		return
	}
	m.incrCPU(OpCPUSlopeArrayLit * int64(end-sv.Offset))
	var seen map[*FuncValue]bool
	for i := sv.Offset; i < end && len(m.lends) > 0; i++ {
		fv, ok := av.List[i].V.(*FuncValue)
		if !ok || fv.GetIsReal() || seen[fv] {
			continue
		}
		delete(m.lends, fv)
		if len(fv.Captures) == 0 {
			continue // reaches nothing more: no seen entry needed
		}
		m.incrCPU(OpCPUSlopeMapLit + OpCPUSlopeCallCapture*int64(len(fv.Captures)))
		if seen == nil {
			seen = map[*FuncValue]bool{}
		}
		seen[fv] = true
		m.walkCaptures(fv, seen)
	}
}
