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
	stampCrossingValues(m.Realm.ID, m.PeekValues(n)...)
}

// stampCrossingValues performs a cycle-safe walk over tvs and stamps every
// reachable fresh (unreal, !GetIsReal()) heap Object with crossOwner = owner
// if it does not already carry a crossOwner stamp.
func stampCrossingValues(owner PkgID, tvs ...TypedValue) {
	if owner.IsZero() || len(tvs) == 0 {
		return
	}
	var visited map[Object]struct{}
	for i := range tvs {
		stampCrossingValue(owner, tvs[i].V, &visited)
	}
}

func stampCrossingValue(owner PkgID, v Value, visited *map[Object]struct{}) {
	if v == nil {
		return
	}
	switch cv := v.(type) {
	case PointerValue:
		if obj, ok := cv.Base.(Object); ok {
			stampCrossingObject(owner, obj, visited)
		}
		if cv.TV != nil {
			stampCrossingValue(owner, cv.TV.V, visited)
		}
	case *SliceValue:
		if cv != nil {
			if obj, ok := cv.Base.(Object); ok {
				stampCrossingObject(owner, obj, visited)
			}
		}
	case *ArrayValue:
		if cv != nil {
			stampCrossingObject(owner, cv, visited)
		}
	case *StructValue:
		if cv != nil {
			stampCrossingObject(owner, cv, visited)
		}
	case *MapValue:
		if cv != nil {
			stampCrossingObject(owner, cv, visited)
		}
	case *FuncValue:
		if cv != nil {
			stampCrossingObject(owner, cv, visited)
		}
	case *BoundMethodValue:
		if cv != nil {
			stampCrossingObject(owner, cv, visited)
		}
	case *HeapItemValue:
		if cv != nil {
			stampCrossingObject(owner, cv, visited)
		}
	}
}

func stampCrossingObject(owner PkgID, obj Object, visited *map[Object]struct{}) {
	if obj == nil {
		return
	}
	// Real (persisted) objects already have a permanent owning realm ID.
	if obj.GetIsReal() {
		return
	}
	oi := obj.GetObjectInfo()
	if oi == nil {
		return
	}
	// Already stamped by an earlier crossing boundary.
	if oi.crossStamped {
		return
	}
	if *visited == nil {
		*visited = make(map[Object]struct{}, 8)
	}
	if _, seen := (*visited)[obj]; seen {
		return
	}
	(*visited)[obj] = struct{}{}

	oi.SetCrossOwner(owner)

	switch co := obj.(type) {
	case *ArrayValue:
		for i := range co.List {
			stampCrossingValue(owner, co.List[i].V, visited)
		}
	case *StructValue:
		for i := range co.Fields {
			stampCrossingValue(owner, co.Fields[i].V, visited)
		}
	case *MapValue:
		if co.List != nil {
			for cur := co.List.Head; cur != nil; cur = cur.Next {
				stampCrossingValue(owner, cur.Key.V, visited)
				stampCrossingValue(owner, cur.Value.V, visited)
			}
		}
	case *FuncValue:
		for i := range co.Captures {
			stampCrossingValue(owner, co.Captures[i].V, visited)
		}
	case *BoundMethodValue:
		stampCrossingValue(owner, co.Receiver.V, visited)
		if co.Func != nil {
			stampCrossingObject(owner, co.Func, visited)
		}
	case *HeapItemValue:
		stampCrossingValue(owner, co.Value.V, visited)
	}
}

// objectEffectiveOwner returns (ownerPkgID, isOwned) for obj.
// Returns (PkgID{}, false) when obj is Fresh (unreal and unstamped).
func objectEffectiveOwner(obj Object) (PkgID, bool) {
	if obj == nil {
		return PkgID{}, false
	}
	if obj.GetIsReal() {
		return obj.GetObjectID().PkgID, true
	}
	if oi := obj.GetObjectInfo(); oi != nil && oi.crossStamped {
		return oi.ID.PkgID, true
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
// `v.(mut *T)` (ADR §3.4): succeeds iff the concrete object is Fresh or owned
// by the currently active writable realm R_act.
func checkMutAssertOwner(m *Machine, xv *TypedValue) bool {
	if xv == nil || xv.V == nil {
		return true
	}
	obj := baseObjectOfValue(xv.V)
	owner, owned := objectEffectiveOwner(obj)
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
