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
		return !owned && obj != nil && obj.GetObjectInfo().v3Epoch == m.v3Epoch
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

// ifaceHidesMutMethod reports whether concrete type xt implements any method
// of non-empty interface it via a non-crossing `mut` receiver.
func ifaceHidesMutMethod(store Store, it *InterfaceType, xt Type) bool {
	if it == nil || len(it.Methods) == 0 || xt == nil {
		return false
	}
	dt := unwrapDeclaredType(xt)
	if dt == nil {
		return false
	}
	canon := dt.Canonical()
	for i := range it.Methods {
		mname := it.Methods[i].Name
		if idx, ok := dt.lookupMethod(mname); ok && int(idx) < len(canon.Methods) {
			if fv, ok := canon.Methods[idx].V.(*FuncValue); ok && fv != nil {
				if mft := v3MethodFuncType(store, fv); mft != nil && !mft.IsCrossing() && len(mft.Params) > 0 {
					if IsMutType(mft.Params[0].Type) {
						return true
					}
				}
			}
		}
	}
	return false
}
