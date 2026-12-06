package gnolang

// Interrealm v3 runtime primitives:
// 1. Crossing Stamp Rule (ADR §7.2): stamp Fresh (unreal) objects leaving
//    RW(A) (or /e/) via crossing call args, crossing returns, or xfn captures.
// 2. Bucket B Checked Mutable Type Assertion (ADR §3.4): O(1) owner check
//    verifying owner(v) ∈ {R_act, Fresh} for `v.(mut *T)`.

// stampCrossingReturn stamps any fresh (unreal) objects reachable from the
// return values of a crossing call frame leaving RW(m.Realm).
func (m *Machine) stampCrossingReturn(cfr *Frame) {
	if cfr == nil || !cfr.WithCross || m.Realm == nil || m.Realm.ID.IsImmutablePkg() {
		return
	}
	if cfr.Func == nil {
		return
	}
	ft := cfr.Func.GetType(m.Store)
	if ft == nil || len(ft.Results) == 0 {
		return
	}
	n := len(ft.Results)
	if len(m.Values) < n {
		return
	}
	m.stampCrossingValues(m.Realm.ID, m.PeekValues(n)...)
}

// stampCrossingValues performs an iterative, cycle-safe walk over tvs and
// stamps every reachable fresh (unreal, !GetIsReal()) heap Object with
// crossOwner = owner in m.crossOwners if it does not already carry one.
// An explicit worklist avoids Go stack overflow on deep linked structures.
func (m *Machine) stampCrossingValues(owner PkgID, tvs ...TypedValue) {
	if m == nil || owner.IsZero() || len(tvs) == 0 {
		return
	}
	var (
		work        = make([]Value, 0, len(tvs))
		visitedObjs map[Object]struct{}
		visitedTVs  map[*TypedValue]struct{}
	)
	for i := range tvs {
		if tvs[i].V != nil {
			work = append(work, tvs[i].V)
		}
	}
	pushObj := func(obj Object) {
		if obj == nil || obj.GetIsReal() {
			return
		}
		if m.crossOwners != nil {
			if _, stamped := m.crossOwners[obj]; stamped {
				return
			}
		}
		if visitedObjs == nil {
			visitedObjs = make(map[Object]struct{}, 8)
		}
		if _, seen := visitedObjs[obj]; seen {
			return
		}
		visitedObjs[obj] = struct{}{}
		if m.crossOwners == nil {
			m.crossOwners = make(map[Object]PkgID, 8)
		}
		m.crossOwners[obj] = owner

		switch co := obj.(type) {
		case *ArrayValue:
			for i := range co.List {
				if co.List[i].V != nil {
					work = append(work, co.List[i].V)
				}
			}
		case *StructValue:
			for i := range co.Fields {
				if co.Fields[i].V != nil {
					work = append(work, co.Fields[i].V)
				}
			}
		case *MapValue:
			if co.List != nil {
				for cur := co.List.Head; cur != nil; cur = cur.Next {
					if cur.Key.V != nil {
						work = append(work, cur.Key.V)
					}
					if cur.Value.V != nil {
						work = append(work, cur.Value.V)
					}
				}
			}
		case *FuncValue:
			for i := range co.Captures {
				if co.Captures[i].V != nil {
					work = append(work, co.Captures[i].V)
				}
			}
		case *BoundMethodValue:
			if co.Receiver.V != nil {
				work = append(work, co.Receiver.V)
			}
			if co.Func != nil {
				work = append(work, co.Func)
			}
		case *HeapItemValue:
			if co.Value.V != nil {
				work = append(work, co.Value.V)
			}
		}
	}

	for len(work) > 0 {
		v := work[len(work)-1]
		work = work[:len(work)-1]
		switch cv := v.(type) {
		case PointerValue:
			if obj, ok := cv.Base.(Object); ok {
				pushObj(obj)
			}
			if cv.TV != nil && cv.TV.V != nil {
				if visitedTVs == nil {
					visitedTVs = make(map[*TypedValue]struct{}, 8)
				}
				if _, seen := visitedTVs[cv.TV]; !seen {
					visitedTVs[cv.TV] = struct{}{}
					work = append(work, cv.TV.V)
				}
			}
		case *SliceValue:
			if cv != nil {
				if obj, ok := cv.Base.(Object); ok {
					pushObj(obj)
				}
			}
		case *ArrayValue:
			if cv != nil {
				pushObj(cv)
			}
		case *StructValue:
			if cv != nil {
				pushObj(cv)
			}
		case *MapValue:
			if cv != nil {
				pushObj(cv)
			}
		case *FuncValue:
			if cv != nil {
				pushObj(cv)
			}
		case *BoundMethodValue:
			if cv != nil {
				pushObj(cv)
			}
		case *HeapItemValue:
			if cv != nil {
				pushObj(cv)
			}
		}
	}
}

// objectEffectiveOwner returns (ownerPkgID, isOwned) for obj.
// Returns (PkgID{}, false) when obj is Fresh (unreal and unstamped).
func (m *Machine) objectEffectiveOwner(obj Object) (PkgID, bool) {
	if obj == nil {
		return PkgID{}, false
	}
	if obj.GetIsReal() {
		return obj.GetObjectID().PkgID, true
	}
	// An unreal object a realm allocated (or of a type it declares) is its
	// pending state, e.g. while suspended in a crossing call; checked before
	// crossOwners so passing it through another realm's crossing call cannot relabel it.
	if p := obj.GetObjectID().PkgID; p.IsRealmPkg() {
		return p, true
	}
	if m != nil && m.crossOwners != nil {
		if p, ok := m.crossOwners[obj]; ok {
			return p, true
		}
	}
	return PkgID{}, false
}

// baseObjectOfValue extracts the underlying heap Object backing a mutable
// reference value (pointer, slice, map, etc.) for Bucket B v.(mut *T) checks.
func baseObjectOfValue(v Value) Object {
	if v == nil {
		return nil
	}
	switch cv := v.(type) {
	case PointerValue:
		obj, _ := cv.Base.(Object)
		return obj
	case *SliceValue:
		if cv == nil {
			return nil
		}
		obj, _ := cv.Base.(Object)
		return obj
	case Object:
		return cv
	default:
		return nil
	}
}

// checkMutAssertOwner enforces the O(1) Bucket B runtime ownership check for
// `v.(mut *T)` (ADR §3.4 & D1): succeeds iff no read-only stretch is active
// for stored/crossed objects and the concrete object is Fresh or owned by the
// currently active writable realm R_act.
func checkMutAssertOwner(m *Machine, xv *TypedValue) bool {
	if xv == nil || xv.V == nil {
		return true
	}
	obj := baseObjectOfValue(xv.V)
	owner, owned := m.objectEffectiveOwner(obj)
	if m != nil && m.v3ReadOnly {
		// D1 (ADR §7.1): while read-only v3 code runs, no realm is writable;
		// only fresh objects allocated within the active v3ReadOnly stretch pass.
		_, crossed := m.crossOwners[obj]
		return obj != nil && !obj.GetIsReal() && !crossed && obj.GetObjectInfo().v3Epoch == m.v3Epoch
	}
	if !owned {
		// Fresh object: always mutable in the active writable frame.
		return true
	}
	// Immutable packages (/p/ or stdlib) are never writable post-init.
	if owner.IsImmutablePkg() && m.Stage == StageRun {
		return false
	}
	// Owned by a realm: must match the active writable realm R_act.
	if m.Realm == nil || m.viewOnly {
		return false
	}
	return owner == m.Realm.ID
}

// v3MethodFuncType returns fv's unbound *FuncType with 0.10 mut/scoped
// qualifiers preserved even when DeclaredType.Methods was decoded from store.
func v3MethodFuncType(store Store, fv *FuncValue) *FuncType {
	if fv == nil {
		return nil
	}
	if store != nil {
		if fd, ok := fv.GetSource(store).(*FuncDecl); ok && fd != nil && fd.IsMethod {
			if rft, ok1 := getTypeSafe(&fd.Recv).(FieldType); ok1 {
				if bft, ok2 := getTypeSafe(&fd.Type).(*FuncType); ok2 && bft != nil {
					return bft.UnboundType(rft)
				}
			}
		}
	}
	return fv.GetType(store)
}

type v3CompatKey struct {
	act, exp Type
	ro       bool
}

// resolveV3ConcreteMethod resolves mname on xt (including promoted embedded
// methods) and reports whether every pointer hop to the receiver is `mut`.
// rootMut stands for xt's own mark: dynamic types never carry it.
func resolveV3ConcreteMethod(store Store, callerPath string, xt Type, mname Name, rootMut bool) (*FuncType, bool, bool) {
	if xt == nil {
		return nil, false, false
	}
	w := newEmbedWalk(nil, xt)
	hops, status := w.lookup(callerPath, mname)
	if status != embedLookupFound {
		return nil, false, false
	}
	pathMut := rootMut
	cur := xt
	for i, h := range hops {
		if pt, ok := cur.(*PointerType); ok {
			pathMut = pathMut && (i == 0 || IsMutType(pt))
			cur = pt.Elt
		}
		st, ok := baseOf(cur).(*StructType)
		if !ok || int(h) >= len(st.Fields) {
			return nil, false, false
		}
		ft := st.Fields[h].Type
		if ft != nil && ft.Kind() == PointerKind {
			pathMut = pathMut && IsMutType(ft)
		}
		cur = ft
	}
	if pt, ok := cur.(*PointerType); ok {
		pathMut = pathMut && (len(hops) == 0 || IsMutType(pt))
		cur = pt.Elt
	}
	for {
		dt, ok := cur.(*DeclaredType)
		if !ok || dt == nil {
			return nil, false, false
		}
		canon := dt.Canonical()
		if idx, ok := canon.lookupMethod(mname); ok && int(idx) < len(canon.Methods) &&
			!isRestrictedName(mname, canon.PkgPath, callerPath) {
			if fv, ok := canon.Methods[idx].V.(*FuncValue); ok && fv != nil {
				return v3MethodFuncType(store, fv), pathMut, true
			}
		}
		cur = dt.Base
	}
}

// ifaceHidesMutMethod returns the first method of non-empty interface it that
// xt implements via a non-crossing `mut` receiver or `mut`/`scoped` parameter.
func ifaceHidesMutMethod(store Store, it *InterfaceType, xt Type) (Name, bool) {
	if it == nil || len(it.Methods) == 0 || xt == nil {
		return "", false
	}
	for i := range it.Methods {
		im := &it.Methods[i]
		mft, _, ok := resolveV3ConcreteMethod(store, im.originPkg(it.PkgPath), xt, im.Name, false)
		if ok && mft != nil && !mft.IsCrossing() {
			for j := range mft.Params {
				pt := mft.Params[j].Type
				if (j == 0 && IsMutType(pt)) || (j > 0 && (ContainsBoundaryMutType(pt) || !IsEscapableType(pt))) {
					return im.Name, true
				}
			}
		}
	}
	return "", false
}

// ifaceMethodMutMismatch checks concrete xt against non-empty interface it for
// hidden mut/scoped methods (on non-mut it) and param/result qualifier mismatches.
// rootMut is whether xt itself counts as mut (see resolveV3ConcreteMethod).
func ifaceMethodMutMismatch(store Store, it *InterfaceType, xt Type, isMutIface, rootMut bool) (Name, string, bool) {
	if it == nil || len(it.Methods) == 0 || xt == nil {
		return "", "", false
	}
	if !isMutIface {
		if mname, hides := ifaceHidesMutMethod(store, it, xt); hides {
			return mname, "requires a mut receiver or takes a mut/scoped parameter", true
		}
	}
	for i := range it.Methods {
		im := &it.Methods[i]
		mft, pathMut, ok := resolveV3ConcreteMethod(store, im.originPkg(it.PkgPath), xt, im.Name, rootMut)
		if !ok || mft == nil {
			continue
		}
		if !mft.IsCrossing() && len(mft.Params) > 0 && IsMutType(mft.Params[0].Type) && !pathMut {
			return im.Name, "promoted mut receiver traverses a non-mut embedded pointer", true
		}
		imFT, ok := baseOf(im.Type).(*FuncType)
		if !ok || imFT == nil || len(mft.Params)-1 != len(imFT.Params) || len(mft.Results) != len(imFT.Results) {
			continue
		}
		for k := range imFT.Params {
			ip := imFT.Params[k].Type
			cp := mft.Params[k+1].Type
			if (IsScopedType(ip) && !IsScopedType(cp)) || !v3TypeMutCompat(store, ip, cp, false, nil) {
				return im.Name, "has incompatible mut/scoped parameter qualifier", true
			}
		}
		for k := range imFT.Results {
			ir := imFT.Results[k].Type
			cr := mft.Results[k].Type
			if (IsEscapableType(ir) && !IsEscapableType(cr)) || !v3TypeMutCompat(store, cr, ir, false, nil) {
				return im.Name, "has incompatible mut/scoped result qualifier", true
			}
		}
	}
	return "", "", false
}

// v3TypeMutCompat reports whether actual's mut/scoped qualifiers are compatible
// with expected (invariant under mut indirections, RO-projected under non-mut).
func v3TypeMutCompat(store Store, actual, expected Type, roCtx bool, seen map[v3CompatKey]bool) bool {
	if actual == nil || expected == nil || actual == expected {
		return true
	}
	if seen == nil {
		seen = make(map[v3CompatKey]bool, 4)
	}
	key := v3CompatKey{act: actual, exp: expected, ro: roCtx}
	if seen[key] {
		return true
	}
	seen[key] = true

	actMut := IsMutType(actual) && !roCtx
	expMut := IsMutType(expected) && !roCtx

	if expIt, ok := baseOf(expected).(*InterfaceType); ok {
		if expMut && !actMut {
			return false
		}
		if len(expIt.Methods) == 0 {
			return true
		}
		if actIt, actIface := baseOf(actual).(*InterfaceType); actIface {
			actWasMut := IsMutType(actual) || isROFromMutIface(actual)
			if !expMut && actWasMut {
				return false
			}
			for i := range expIt.Methods {
				im := &expIt.Methods[i]
				for j := range actIt.Methods {
					am := &actIt.Methods[j]
					if am.Name == im.Name && am.originPkg(actIt.PkgPath) == im.originPkg(expIt.PkgPath) {
						if !v3TypeMutCompat(store, am.Type, im.Type, false, seen) {
							return false
						}
						break
					}
				}
			}
			return true
		}
		actForIface := actual
		if roCtx && IsMutType(actual) {
			actForIface = ROProject(actual)
		}
		_, _, bad := ifaceMethodMutMismatch(store, expIt, actForIface, expMut, IsMutType(actForIface))
		return !bad
	}

	if expMut && !actMut {
		return false
	}
	switch expB := baseOf(expected).(type) {
	case *PointerType:
		actP, ok := baseOf(actual).(*PointerType)
		if !ok {
			return true
		}
		if expMut {
			return v3TypeMutCompat(store, actP.Elt, expB.Elt, false, seen) &&
				v3TypeMutCompat(store, expB.Elt, actP.Elt, false, seen)
		}
		return v3TypeMutCompat(store, actP.Elt, expB.Elt, true, seen)
	case *SliceType:
		actS, ok := baseOf(actual).(*SliceType)
		if !ok {
			return true
		}
		if expMut {
			return v3TypeMutCompat(store, actS.Elt, expB.Elt, false, seen) &&
				v3TypeMutCompat(store, expB.Elt, actS.Elt, false, seen)
		}
		return v3TypeMutCompat(store, actS.Elt, expB.Elt, true, seen)
	case *MapType:
		actM, ok := baseOf(actual).(*MapType)
		if !ok {
			return true
		}
		if expMut {
			return v3TypeMutCompat(store, actM.Key, expB.Key, false, seen) &&
				v3TypeMutCompat(store, expB.Key, actM.Key, false, seen) &&
				v3TypeMutCompat(store, actM.Value, expB.Value, false, seen) &&
				v3TypeMutCompat(store, expB.Value, actM.Value, false, seen)
		}
		return v3TypeMutCompat(store, actM.Key, expB.Key, true, seen) &&
			v3TypeMutCompat(store, actM.Value, expB.Value, true, seen)
	case *ArrayType:
		actA, ok := baseOf(actual).(*ArrayType)
		if !ok {
			return true
		}
		return v3TypeMutCompat(store, actA.Elt, expB.Elt, roCtx, seen)
	case *StructType:
		actSt, ok := baseOf(actual).(*StructType)
		if !ok || len(actSt.Fields) != len(expB.Fields) {
			return true
		}
		for i := range expB.Fields {
			if !v3TypeMutCompat(store, actSt.Fields[i].Type, expB.Fields[i].Type, roCtx, seen) {
				return false
			}
		}
		return true
	case *FuncType:
		if IsScopedType(actual) && !IsScopedType(expected) {
			return false
		}
		actF, ok := baseOf(actual).(*FuncType)
		if !ok || len(actF.Params) != len(expB.Params) || len(actF.Results) != len(expB.Results) {
			return true
		}
		for i := range expB.Params {
			ep, ap := expB.Params[i].Type, actF.Params[i].Type
			if (IsScopedType(ep) && !IsScopedType(ap)) || !v3TypeMutCompat(store, ep, ap, false, seen) {
				return false
			}
		}
		for i := range expB.Results {
			er, ar := expB.Results[i].Type, actF.Results[i].Type
			if (IsEscapableType(er) && !IsEscapableType(ar)) || !v3TypeMutCompat(store, ar, er, false, seen) {
				return false
			}
		}
		return true
	default:
		return true
	}
}

// v3PackageNodeForRestore returns pkgPath's PackageNode when opted into 0.10,
// rebuilding it without gas on cold stores where cacheNodes has not booted.
func v3PackageNodeForRestore(ds *defaultStore, pkgPath string) *PackageNode {
	if ds == nil || pkgPath == "" || pkgPath == uversePkgPath {
		return nil
	}
	if bn, ok := ds.cacheNodes.Get(PackageNodeLocation(pkgPath)); ok {
		if pn, ok := bn.(*PackageNode); ok && pn.GetAttribute(ATTR_INTERREALM_V3) == true {
			return pn
		}
		return nil
	}
	mpkg := ds.peekMemPackageNoGas(pkgPath)
	if mpkg == nil || !MemPackageIsInterrealmV3(mpkg) {
		return nil
	}
	return ensureColdPackageNodeNoGas(ds, pkgPath)
}

// ensureColdPackageNodeNoGas rebuilds cacheNodes for standalone NewStore callers
// (such as VM unit tests) that skip PreprocessAllFilesAndSaveBlockNodes; on a
// chain node VMKeeper.Initialize populates cacheNodes at startup before any tx.
func ensureColdPackageNodeNoGas(ds *defaultStore, pkgPath string) *PackageNode {
	if bn, ok := ds.cacheNodes.Get(PackageNodeLocation(pkgPath)); ok {
		pn, _ := bn.(*PackageNode)
		return pn
	}
	mpkg := ds.peekMemPackageNoGas(pkgPath)
	if mpkg == nil {
		return nil
	}
	mpkg = MPFProd.FilterMemPackage(mpkg)
	fork := ds.BeginTransaction(nil, nil, nil, nil)
	m := NewMachineWithOptions(MachineOptions{Store: fork})
	defer m.Release()
	fset := m.ParseMemPackage(mpkg)
	for _, fn := range fset.Files {
		for _, d := range fn.Decls {
			if id, ok := d.(*ImportDecl); ok {
				ensureColdPackageNodeNoGas(ds, id.PkgPath)
			}
		}
	}
	fork = ds.BeginTransaction(nil, nil, nil, nil)
	m2 := NewMachineWithOptions(MachineOptions{Store: fork})
	defer m2.Release()
	pn := NewPackageNode(Name(mpkg.Name), mpkg.Path, fset)
	if MemPackageIsInterrealmV3(mpkg) {
		pn.SetAttribute(ATTR_INTERREALM_V3, true)
	}
	fork.SetBlockNode(pn)
	PredefineFileSet(fork, pn, fset)
	for _, fn := range fset.Files {
		fn = Preprocess(fork, pn, fn).(*FileNode)
		SaveBlockNodes(fork, fn)
	}
	if pn.FileSet == nil {
		pn.FileSet = fset
	}
	ds.SetBlockNode(pn)
	for _, fn := range fset.Files {
		SaveBlockNodes(ds, fn)
	}
	return pn
}

// restoreV3DeclaredTypeMarks marks package-level DeclaredTypes decoded from
// the store and, for 0.10 packages, rebuilds mut/scoped marks from StaticBlock.
func restoreV3DeclaredTypeMarks(ds *defaultStore, tt Type) {
	dt, ok := tt.(*DeclaredType)
	if !ok || dt == nil || dt.v3MarksRestored || !dt.ParentLoc.IsZero() {
		return
	}
	dt.v3MarksRestored = true
	pn := v3PackageNodeForRestore(ds, dt.PkgPath)
	if pn == nil {
		return
	}
	idx, ok := pn.GetLocalIndex(dt.Name)
	if !ok || int(idx) >= len(pn.StaticBlock.Values) {
		return
	}
	srcDT, ok := pn.StaticBlock.Values[idx].GetType().(*DeclaredType)
	if !ok || srcDT == nil {
		return
	}
	restoreV3TypeMarks(ds, dt, srcDT, true, map[Type]bool{})
}

// restoreV3PackageBlockMarks rebuilds mut/scoped marks on exported type aliases
// and package-slot types when a 0.10 PackageValue is decoded from the store.
func restoreV3PackageBlockMarks(ds *defaultStore, pv *PackageValue) {
	if ds == nil || pv == nil {
		return
	}
	pn := v3PackageNodeForRestore(ds, pv.PkgPath)
	if pn == nil {
		return
	}
	// fillPackage already loaded pv.Block into memory during loadObjectSafe.
	blk, _ := pv.Block.(*Block)
	if blk == nil {
		return
	}
	for i := 0; i < len(blk.Values) && i < len(pn.StaticBlock.Values); i++ {
		if tvv, ok := blk.Values[i].V.(TypeValue); ok && tvv.Type != nil {
			if srcT := pn.StaticBlock.Values[i].GetType(); srcT != nil {
				tvv.Type = restoreV3TypeMarks(ds, tvv.Type, srcT, false, map[Type]bool{})
				blk.Values[i].V = tvv
			}
		}
		if blk.Values[i].T != nil && i < len(pn.StaticBlock.Types) && pn.StaticBlock.Types[i] != nil {
			blk.Values[i].T = restoreV3TypeMarks(ds, blk.Values[i].T, pn.StaticBlock.Types[i], false, map[Type]bool{})
		}
	}
}

func restoreV3TypeMarks(ds *defaultStore, dst, src Type, topLevel bool, seen map[Type]bool) Type {
	if dst == nil || src == nil {
		return dst
	}
	switch dt := dst.(type) {
	case *DeclaredType:
		st, ok := src.(*DeclaredType)
		if !ok || st == nil {
			return dst
		}
		if !topLevel {
			restoreV3DeclaredTypeMarks(ds, dt.Canonical())
			if st.isMut && !dt.isMut {
				return WithMut(dt)
			}
			return dst
		}
		if seen[dt] {
			return dt
		}
		seen[dt] = true
		dt.isMut = st.isMut
		dt.Base = restoreV3TypeMarks(ds, dt.Base, st.Base, false, seen)
		for i := range dt.Methods {
			mv, _ := dt.Methods[i].V.(*FuncValue)
			if mv == nil {
				continue
			}
			if idx, ok := st.lookupMethod(mv.Name); ok && int(idx) < len(st.Methods) {
				sm := st.Methods[idx]
				dt.Methods[i].T = restoreV3TypeMarks(ds, dt.Methods[i].T, sm.T, false, seen)
				if smv, ok := sm.V.(*FuncValue); ok && smv != nil {
					mv.Type = restoreV3TypeMarks(ds, mv.Type, smv.Type, false, seen)
				}
			}
		}
		return dt
	case *PointerType:
		st, ok := src.(*PointerType)
		if !ok || seen[dt] {
			return dst
		}
		seen[dt] = true
		dt.isMut = st.isMut
		dt.Elt = restoreV3TypeMarks(ds, dt.Elt, st.Elt, false, seen)
		return dt
	case *SliceType:
		st, ok := src.(*SliceType)
		if !ok || seen[dt] {
			return dst
		}
		seen[dt] = true
		dt.isMut = st.isMut
		dt.Elt = restoreV3TypeMarks(ds, dt.Elt, st.Elt, false, seen)
		return dt
	case *ArrayType:
		st, ok := src.(*ArrayType)
		if !ok || seen[dt] {
			return dst
		}
		seen[dt] = true
		dt.Elt = restoreV3TypeMarks(ds, dt.Elt, st.Elt, false, seen)
		return dt
	case *MapType:
		st, ok := src.(*MapType)
		if !ok || seen[dt] {
			return dst
		}
		seen[dt] = true
		dt.isMut = st.isMut
		dt.Key = restoreV3TypeMarks(ds, dt.Key, st.Key, false, seen)
		dt.Value = restoreV3TypeMarks(ds, dt.Value, st.Value, false, seen)
		return dt
	case *StructType:
		st, ok := src.(*StructType)
		if !ok || seen[dt] {
			return dst
		}
		seen[dt] = true
		for i := 0; i < len(dt.Fields) && i < len(st.Fields); i++ {
			dt.Fields[i].Type = restoreV3TypeMarks(ds, dt.Fields[i].Type, st.Fields[i].Type, false, seen)
		}
		return dt
	case *InterfaceType:
		st, ok := src.(*InterfaceType)
		if !ok || seen[dt] {
			return dst
		}
		seen[dt] = true
		if (dt.isMut != st.isMut || dt.roFromMut != st.roFromMut) && len(dt.Methods) == 0 {
			cp := *dt
			cp.isMut = st.isMut
			cp.roFromMut = st.roFromMut
			return &cp
		}
		dt.isMut = st.isMut
		dt.roFromMut = st.roFromMut
		for i := range dt.Methods {
			id := dt.Methods[i].idName(dt.PkgPath)
			for j := range st.Methods {
				if st.Methods[j].idName(st.PkgPath) == id {
					dt.Methods[i].Type = restoreV3TypeMarks(ds, dt.Methods[i].Type, st.Methods[j].Type, false, seen)
					break
				}
			}
		}
		return dt
	case *FuncType:
		st, ok := src.(*FuncType)
		if !ok || seen[dt] {
			return dst
		}
		seen[dt] = true
		dt.isScoped = st.isScoped
		dt.bound = nil
		for i := 0; i < len(dt.Params) && i < len(st.Params); i++ {
			dt.Params[i].Type = restoreV3TypeMarks(ds, dt.Params[i].Type, st.Params[i].Type, false, seen)
		}
		for i := 0; i < len(dt.Results) && i < len(st.Results); i++ {
			dt.Results[i].Type = restoreV3TypeMarks(ds, dt.Results[i].Type, st.Results[i].Type, false, seen)
		}
		return dt
	case *tupleType:
		st, ok := src.(*tupleType)
		if !ok || seen[dt] {
			return dst
		}
		seen[dt] = true
		for i := 0; i < len(dt.Elts) && i < len(st.Elts); i++ {
			dt.Elts[i] = restoreV3TypeMarks(ds, dt.Elts[i], st.Elts[i], false, seen)
		}
		return dt
	default:
		return dst
	}
}
