package gnolang

import "fmt"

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
			// A RefValue base is stored, so never fresh: nothing to stamp.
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

// baseObjectOfValue returns the heap Object backing a reference value
// (pointer, slice, map, etc.), loading it from store when only its RefValue
// is in memory: an owner check must not depend on what the cache holds.
func baseObjectOfValue(store Store, v Value) Object {
	switch cv := v.(type) {
	case PointerValue:
		return cv.GetBase(store)
	case *SliceValue:
		if cv == nil {
			return nil
		}
		if av := cv.GetBase(store); av != nil {
			return av
		}
		return nil
	case RefValue:
		if cv.PkgPath != "" {
			return nil // a package, never a writable value
		}
		return store.GetObject(cv.ObjectID)
	case Object:
		return cv
	default:
		return nil
	}
}

// isEmptyStructOrPtr reports whether t is a zero-field struct type or a pointer
// to one (never `*any` or `*I` that happens to hold an empty struct value).
func isEmptyStructOrPtr(t Type) bool {
	if t == nil {
		return false
	}
	if pt, ok := baseOf(t).(*PointerType); ok {
		t = pt.Elt
	}
	st, ok := baseOf(t).(*StructType)
	return ok && len(st.Fields) == 0
}

// checkMutAssertOwner enforces the O(1) Bucket B runtime ownership check for
// `v.(mut *T)` (ADR §3.4 & D1): returns "" on success, or the refusal format
// string (v3ErrMutAssertRO / v3ErrMutAssertImmutable / v3ErrMutAssertOwner).
func checkMutAssertOwnerErr(m *Machine, xv *TypedValue) string {
	if xv == nil || xv.V == nil {
		return ""
	}
	obj := baseObjectOfValue(m.Store, xv.V)
	if obj == nil {
		// Primitive value (int, string, bool, etc.) or nil-backed empty slice:
		// carries no shared mutable state.
		if xv.T != nil {
			if _, ok := baseOf(xv.T).(PrimitiveType); ok {
				return ""
			}
		}
		if sv, ok := xv.V.(*SliceValue); ok && (sv == nil || sv.Base == nil) {
			return ""
		}
		return v3ErrMutAssertOwner
	}
	owner, owned := m.objectEffectiveOwner(obj)
	if isEmptyStructOrPtr(xv.T) && owned && owner.IsStdlibPkg() {
		var sv *StructValue
		switch o := obj.(type) {
		case *StructValue:
			sv = o
		case *HeapItemValue:
			if inner := baseObjectOfValue(m.Store, o.Value.V); inner != nil {
				sv, _ = inner.(*StructValue)
			}
		}
		if sv != nil && len(sv.Fields) == 0 {
			// Zero-field stdlib struct (e.g., io.Discard, &os.stdoutWriter{}):
			// holds no mutable fields and never belongs to a realm.
			return ""
		}
	}
	if m.v3ReadOnly {
		// D1 (ADR §7.1): while read-only v3 code runs, no realm is writable;
		// only fresh objects allocated within the active v3ReadOnly stretch pass.
		_, crossed := m.crossOwners[obj]
		if !obj.GetIsReal() && !crossed && obj.GetObjectInfo().v3Epoch == m.v3Epoch {
			return ""
		}
		return v3ErrMutAssertRO
	}
	if !owned {
		// Fresh object: always mutable in the active writable frame.
		return ""
	}
	// Immutable packages (/p/ or stdlib) are never writable post-init
	// (StageRun, or another package's StageAdd).
	if owner.IsImmutablePkg() && (m.Stage == StageRun || (m.Stage == StageAdd && owner != m.addPkgID)) {
		return v3ErrMutAssertImmutable
	}
	// Owned by a realm: must match the active writable realm R_act.
	if m.Realm == nil || m.viewOnly {
		return v3ErrMutAssertRO
	}
	if owner != m.Realm.ID {
		return v3ErrMutAssertOwner
	}
	return ""
}

func checkMutAssertOwner(m *Machine, xv *TypedValue) bool {
	return checkMutAssertOwnerErr(m, xv) == ""
}

// v3AssertMarksOK reports whether a value of type xt may be asserted to t,
// whose TypeID is equal, in a 0.10 package: TypeID ignores mut/scoped marks,
// so they are compared here. The owner check stands in for the top mark of a
// mut assertion; a plain assertion yields a read-only view.
func v3AssertMarksOK(m *Machine, xt, t Type, isMutAssert bool) bool {
	if xt == t || m.Package == nil || !isPackageV3(m.Store, m.Package.PkgPath) {
		return true
	}
	if isMutAssert {
		// A plain func never widens to `mut func` via `a.(mut func())`:
		// `mut func` carries its own Mut mark in xt (persisted by D4),
		// whereas pointer/slice/map/interface rely on the runtime owner check.
		if _, isFunc := baseOf(xt).(*FuncType); isFunc {
			return v3TypeMutCompat(m.Store, xt, t, false, nil)
		}
		return v3TypeMutCompat(m.Store, WithMut(xt), WithMut(t), false, nil)
	}
	return !v3AssertAddsMark(xt, t, map[[2]Type]bool{}) && v3TypeMutCompat(m.Store, xt, t, true, nil)
}

// v3IfaceAssertRootMut reports the rootMut passed to ifaceMethodMutMismatch
// for an interface assertion/switch on dynamic value type xt. Reference types
// rely on checkMutAssertOwner for top-level mutability; plain func types carry
// their own Mut mark in xt (D4) and must not gain a mut receiver via `mut any`.
func v3IfaceAssertRootMut(xt Type, isMutAssert bool) bool {
	if !isMutAssert {
		return false
	}
	if _, isFunc := baseOf(xt).(*FuncType); isFunc {
		return IsMutType(xt)
	}
	return true
}

// v3AssertAddsMark reports whether t marks `mut` a reference that xt, the
// value's own type, leaves plain: a read-only assertion may drop a mark but
// never add one (D4). Func types are compared by v3TypeMutCompat.
func v3AssertAddsMark(xt, t Type, seen map[[2]Type]bool) bool {
	if xt == nil || t == nil || xt == t || seen[[2]Type{xt, t}] {
		return false
	}
	seen[[2]Type{xt, t}] = true
	if v3OwnMark(t) && !v3OwnMark(xt) {
		return true
	}
	switch et := t.(type) {
	case *PointerType:
		at, ok := xt.(*PointerType)
		return ok && v3AssertAddsMark(at.Elt, et.Elt, seen)
	case *SliceType:
		at, ok := xt.(*SliceType)
		return ok && v3AssertAddsMark(at.Elt, et.Elt, seen)
	case *ArrayType:
		at, ok := xt.(*ArrayType)
		return ok && v3AssertAddsMark(at.Elt, et.Elt, seen)
	case *MapType:
		at, ok := xt.(*MapType)
		return ok && (v3AssertAddsMark(at.Key, et.Key, seen) || v3AssertAddsMark(at.Value, et.Value, seen))
	case *StructType:
		at, ok := xt.(*StructType)
		if !ok || len(at.Fields) != len(et.Fields) {
			return false
		}
		for i := range et.Fields {
			if v3AssertAddsMark(at.Fields[i].Type, et.Fields[i].Type, seen) {
				return true
			}
		}
	}
	return false
}

// v3OwnMark is t's own `mut` mark; a named type's is its mut form, not its base's.
func v3OwnMark(t Type) bool {
	if dt, ok := t.(*DeclaredType); ok {
		return dt.isMut
	}
	return IsMutType(t)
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

// recvCarriesWrite reports whether src is a method whose receiver carries
// write access as the checker counts it (ATTR_V3_MUT_RECV): a mut receiver, a
// value receiver with mut fields (D3), or a scoped one. Only 0.10 code has it.
func recvCarriesWrite(src BlockNode) bool {
	fd, ok := src.(*FuncDecl)
	return ok && fd.IsMethod && fd.GetAttribute(ATTR_V3_MUT_RECV) == true
}

// isIfaceCall reports whether cx calls a method through an interface.
func isIfaceCall(cx *CallExpr) bool {
	sx, ok := cx.Func.(*SelectorExpr)
	return ok && (sx.Path.Type == VPInterface || sx.Path.Type == VPDerefInterface)
}

// v3ROMode classifies the read-only restriction for a 0.10-aware call.
type v3ROMode uint8

const (
	v3RONone       v3ROMode = iota
	v3ROStoredOnly          // 0.9 plain-interface call/embed/bind in a 0.10 realm: m.v3ReadOnly = true, m.v3StoredOnly = true (blocks stored writes, R2.5-taints fresh)
	v3ROStrict              // 0.10 read-only stretch: m.v3ReadOnly = true (blocks stored and pre-existing fresh writes)
)

// plainIfaceMutCall reports the read-only mode when cx reaches src, a method
// whose receiver carries write (recvCarriesWrite), through an interface not
// typed `mut I`: a 0.10 caller runs v3ROStrict; a 0.9 caller in a 0.10 realm
// runs v3ROStoredOnly (blocking stored realm writes while letting 0.9 code
// such as p/nt/ufmt write its own fresh strings.Builder/bytes.Buffer).
func (m *Machine) plainIfaceMutCall(cx *CallExpr, fv *FuncValue, src BlockNode, caller *PackageValue) v3ROMode {
	if cx == nil || cx.GetAttribute(ATTR_V3_MUT_IFACE_CALL) == true {
		return v3RONone
	}
	// A 0.10 read-only interface method (IfaceMethodRead) implemented by
	// unchecked 0.9 code must run strictly read-only at runtime.
	if cx.GetAttribute(ATTR_V3_RO_IFACE_CALL) == true && fv != nil && !isPackageV3(m.Store, fv.PkgPath) {
		return v3ROStrict
	}
	// print/println invokes String()/Error() as an implicit read-only interface call.
	if cx.printMethod {
		if recvCarriesWrite(src) {
			if caller == nil {
				return v3ROStrict
			}
			return m.plainIfaceRuleFor(caller.PkgPath)
		}
		if fv != nil && !isPackageV3(m.Store, fv.PkgPath) {
			if caller != nil {
				return m.plainIfaceRuleFor(caller.PkgPath)
			}
			if m.Realm != nil && isPackageV3(m.Store, m.Realm.Path) {
				return v3ROStrict
			}
		}
	}
	if !isIfaceCall(cx) || !recvCarriesWrite(src) {
		return v3RONone
	}
	if caller == nil {
		return v3ROStrict
	}
	return m.plainIfaceRuleFor(caller.PkgPath)
}

// plainIfaceMutValue is plainIfaceMutCall for a method value formed through a
// plain interface (an iface call itself is judged by plainIfaceMutCall), or a
// method reached through an embedded plain-interface field (resolveLazyBound).
func (m *Machine) plainIfaceMutValue(f *callFacts, src BlockNode, caller *PackageValue) v3ROMode {
	mode := f.plainEmbed
	if !recvCarriesWrite(src) {
		// A 0.9 method reached through an embedded plain-interface field has
		// no static receiver check: honour plainEmbed (upgrading stored-only
		// to strict for 0.10 callers).
		if mode != v3RONone && f.fv != nil && !isPackageV3(m.Store, f.fv.PkgPath) {
			if mode == v3ROStoredOnly && (caller == nil || isPackageV3(m.Store, caller.PkgPath)) {
				return v3ROStrict
			}
			return mode
		}
		return v3RONone
	}
	if f.plainBind != "" && !isIfaceCall(f.cx) {
		if bm := m.plainIfaceRuleFor(f.plainBind); bm > mode {
			mode = bm
		}
	}
	// Inside a 0.10 realm, a 0.10 caller reaching a 0.9 plain embed or 0.9
	// plain-bound method value always runs strict (in a 0.9 realm, 0.9 embed
	// and bind keep #6495's rules because 0.9 cannot write `mut`).
	if mode == v3ROStoredOnly && (caller == nil || isPackageV3(m.Store, caller.PkgPath)) {
		mode = v3ROStrict
	}
	return mode
}

// plainIfaceRuleFor reports the read-only mode when code/struct of pkgPath
// reaches a mut-receiver method through a plain interface.
func (m *Machine) plainIfaceRuleFor(pkgPath string) v3ROMode {
	if isPackageV3(m.Store, pkgPath) {
		return v3ROStrict
	}
	if m.Realm != nil && isPackageV3(m.Store, m.Realm.Path) {
		return v3ROStoredOnly
	}
	return v3RONone
}

// plainIfaceBindPkg returns the package that formed bmv through a plain
// interface: a lazy bind not marked scoped (a `mut I` method value is scoped,
// so never stored), or "".
func (bmv *BoundMethodValue) plainIfaceBindPkg() string {
	if bmv == nil || !bmv.IsLazy() || bmv.v3ScopedBMV {
		return ""
	}
	return bmv.MethodPkg
}

// mutErasedCall reports whether checked code calls fv through a value or an
// interface whose static type lacks a mut mark fv's parameters carry (laundered
// by gno 0.9 code): the caller vouched for no such write, so the call runs read-only.
func (m *Machine) mutErasedCall(cx *CallExpr, fv *FuncValue, src BlockNode, bound bool) bool {
	sft := cx.valueFT
	if sft == nil {
		return false
	}
	sps := sft.Params
	var dps []FieldType
	if fd, ok := src.(*FuncDecl); ok && fd.IsMethod {
		bft, ok := getTypeSafe(&fd.Type).(*FuncType)
		if !ok || bft == nil || bft.IsCrossing() {
			return false
		}
		dps = bft.Params
		if !bound { // a method expression: its first parameter is the receiver
			rft, ok := getTypeSafe(&fd.Recv).(FieldType)
			if !ok || len(sps) == 0 {
				return false
			}
			if !v3ParamCompat(m.Store, sps[0].Type, rft.Type) {
				return true
			}
			sps = sps[1:]
		} // bound: plainIfaceMutCall judges the receiver
	} else {
		dft := fv.GetType(m.Store)
		if dft == nil || dft == sft || dft.IsCrossing() {
			return false
		}
		dps = dft.Params
	}
	if len(dps) != len(sps) {
		return false
	}
	for i := range sps {
		if !v3ParamCompat(m.Store, sps[i].Type, dps[i].Type) {
			return true
		}
	}
	return false
}

// mutFuncErased reports whether a `mut func` literal is entered by a call whose
// static type does not say mut (through `any`, or from gno 0.9 code): that
// caller did not see that the call writes, so the call runs read-only.
func mutFuncErased(cx *CallExpr, src BlockNode) bool {
	return src.GetAttribute(ATTR_V3_MUT_LIT) == true &&
		(cx == nil || cx.valueFT == nil || !cx.valueFT.Mut)
}

// v3ParamCompat reports whether a parameter of static type sp may receive
// what the declared parameter type dp asks for, marks included.
func v3ParamCompat(store Store, sp, dp Type) bool {
	return sp == dp || v3TypeMutCompat(store, sp, dp, false, nil)
}

// assertLentParams refuses a checked call that hands a scoped value to a
// function that is unchecked (gno 0.9) or declares that parameter unscoped:
// the static rule that a lent callback is never kept does not bind such code.
// Another realm's function is refused too (Law B2): the static type of a func
// variable does not tell whose function it holds.
// The refusal is a Gno panic, which the caller may recover like any other.
func (m *Machine) assertLentParams(lent []int, fv *FuncValue, bound bool) {
	ft := v3MethodFuncType(m.Store, fv)
	off := 0
	if fv.IsMethod && bound {
		off = 1 // the receiver; a method expression's call passes it as an argument
	}
	checked := ft != nil && isPackageV3(m.Store, fv.PkgPath)
	for _, i := range lent {
		if !checked || i+off >= len(ft.Params) || IsEscapableType(ft.Params[i+off].Type) {
			m.Panic(typedString(fmt.Sprintf(refuseV3LentToUnchecked, fv.PkgPath, fv.Name)))
		}
	}
	// The acting realm also names a realm whose code runs read-only.
	r := m.actingRealm()
	if (IsRealmPath(fv.PkgPath) || IsEphemeralPath(fv.PkgPath)) && (r == nil || r.Path != fv.PkgPath) && m.Package.PkgPath != fv.PkgPath {
		name := fv.Name
		if name == "" {
			name = "func literal"
		}
		m.Panic(typedString(fmt.Sprintf(refuseV3LentToRealm, fv.PkgPath, name)))
	}
}

type v3CompatKey struct {
	act, exp Type
	ro       bool
}

// resolveV3ConcreteMethod resolves mname on xt (including promoted embedded
// methods), returning its unbound method signature, the resolved receiver type
// before dereferencing into the method table, and whether every
// pointer/interface hop to the receiver is `mut`.
// rootMut stands for xt's own mark: dynamic types never carry it.
func resolveV3ConcreteMethod(store Store, callerPath string, xt Type, mname Name, rootMut bool) (*FuncType, Type, bool, bool) {
	if xt == nil {
		return nil, nil, false, false
	}
	w := newEmbedWalk(nil, xt)
	hops, status := w.lookup(callerPath, mname)
	if status != embedLookupFound {
		return nil, nil, false, false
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
			return nil, nil, false, false
		}
		ft := st.Fields[h].Type
		if ft != nil && (ft.Kind() == PointerKind || ft.Kind() == InterfaceKind) {
			pathMut = pathMut && IsMutType(ft)
		}
		cur = ft
	}
	recvCur := cur
	if pt, ok := cur.(*PointerType); ok {
		pathMut = pathMut && (len(hops) == 0 || IsMutType(pt))
		cur = pt.Elt
	}
	for {
		if it, ok := baseOf(cur).(*InterfaceType); ok {
			// Promoted from an embedded interface: a mut or 0.9/unknown method
			// requires the embedded interface field itself to be mut; a 0.10
			// read-only or crossing method requires no mut on the embedded field.
			for i := range it.Methods {
				em := &it.Methods[i]
				if em.Name == mname && !isRestrictedName(mname, em.originPkg(it.PkgPath), callerPath) {
					if mft, ok := baseOf(em.Type).(*FuncType); ok {
						var recvT Type = &InterfaceType{}
						if !mft.IsCrossing() && (em.MutRecv == IfaceMethodMut || em.MutRecv == IfaceMethodUnknown) {
							recvT = WithMut(cur)
						}
						return mft.UnboundType(FieldType{Type: recvT}), recvCur, pathMut, true
					}
					break
				}
			}
			return nil, nil, false, false
		}
		dt, ok := cur.(*DeclaredType)
		if !ok || dt == nil {
			return nil, nil, false, false
		}
		canon := dt.Canonical()
		if idx, ok := canon.lookupMethod(mname); ok && int(idx) < len(canon.Methods) &&
			!isRestrictedName(mname, canon.PkgPath, callerPath) {
			if fv, ok := canon.Methods[idx].V.(*FuncValue); ok && fv != nil {
				return v3MethodFuncType(store, fv), recvCur, pathMut, true
			}
		}
		cur = dt.Base
	}
}

// isUnboundCrossing reports whether unbound method signature mft (receiver at
// Params[0]) is a crossing method (first method parameter Params[1] is `realm`).
func isUnboundCrossing(mft *FuncType) bool {
	return mft != nil && len(mft.Params) > 1 && mft.Params[1].Type == gRealmType
}

// ifaceHidesMutMethod returns the first method of non-empty interface it that
// xt implements with a realm or non-lent scoped parameter or a non-escapable
// result, or that it cannot resolve on xt. A mut receiver runs read-only (D1).
func ifaceHidesMutMethod(store Store, it *InterfaceType, xt Type) (Name, bool) {
	if it == nil || it == gRealmType.Base || len(it.Methods) == 0 || xt == nil {
		return "", false
	}
	for i := range it.Methods {
		im := &it.Methods[i]
		if im.MutRecv == IfaceMethodMut {
			continue // uncallable on plain interface it
		}
		mft, _, _, ok := resolveV3ConcreteMethod(store, im.originPkg(it.PkgPath), xt, im.Name, false)
		if !ok || mft == nil {
			return im.Name, true
		}
		start := 1
		if isUnboundCrossing(mft) {
			start = 2 // Params[1] is `cur realm`, allowed on plain crossing interfaces
		}
		for j := start; j < len(mft.Params); j++ {
			if plainIfaceParamNeedsMut(mft.Params[j].Type) {
				return im.Name, true
			}
		}
		for j := range mft.Results {
			if !IsEscapableType(mft.Results[j].Type) {
				return im.Name, true
			}
		}
	}
	return "", false
}

// ifaceMethodMutMismatch checks concrete xt against non-empty interface it,
// for checked (0.10) code, for hidden mut/scoped methods (on non-mut it) and
// receiver/param/result qualifier mismatches. rootMut is whether xt is mut.
func ifaceMethodMutMismatch(store Store, it *InterfaceType, xt Type, isMutIface, rootMut bool) (Name, string, bool) {
	if it == nil || it == gRealmType.Base || len(it.Methods) == 0 || xt == nil {
		return "", "", false
	}
	if !isMutIface {
		if mname, hides := ifaceHidesMutMethod(store, it, xt); hides {
			return mname, v3PlainIfaceHides, true
		}
	}
	// A non-reference value (struct, array, primitive, etc.) is held by value,
	// not viewed through a pointer (D3): only an embedded non-mut pointer hop
	// can make a promoted receiver read-only.
	if !canBeMut(xt) {
		rootMut = true
	}
	for i := range it.Methods {
		im := &it.Methods[i]
		mft, recvCur, pathMut, ok := resolveV3ConcreteMethod(store, im.originPkg(it.PkgPath), xt, im.Name, rootMut)
		if !ok || mft == nil {
			return im.Name, "cannot be resolved", true
		}
		isCrossing := isUnboundCrossing(mft)
		concCarriesWrite := len(mft.Params) > 0 && !isCrossing && ContainsBoundaryMutType(mft.Params[0].Type)
		// A 0.10 read-only interface method cannot be satisfied by a 0.10
		// concrete method whose receiver carries write access (neither on plain
		// I nor on mut I, since mut I narrows to plain I).
		if im.MutRecv == IfaceMethodRead && concCarriesWrite {
			return im.Name, "requires a mut receiver, but interface method is read-only", true
		}
		// Receiver mutability / path check:
		// - On mut I: check every method's receiver path and mutability.
		// - On plain I: IfaceMethodMut is uncallable (enforced at deploy time),
		//   so skip receiver pathMut check; non-mut value receivers (including
		//   crossing ones with mut fields) still verify the path, while mut-typed
		//   receivers keep runtime plainIfaceMutCall guards (0.9/crossing).
		checkRecv := len(mft.Params) > 0 && (isMutIface || (im.MutRecv != IfaceMethodMut && !IsMutType(mft.Params[0].Type)))
		if checkRecv {
			recvDecl := mft.Params[0].Type
			if ContainsBoundaryMutType(recvDecl) && !pathMut {
				if !rootMut && recvCur == xt {
					return im.Name, "requires a mut receiver", true
				}
				return im.Name, "promoted mut receiver traverses a non-mut embedded pointer", true
			}
			if isMutIface && !pathMut {
				if dt := unwrapDeclaredType(recvCur); dt != nil && !isPackageV3(store, dt.PkgPath) {
					if !rootMut && recvCur == xt {
						return im.Name, "requires a mut receiver", true
					}
					return im.Name, "promoted 0.9 receiver traverses a non-mut embedded pointer", true
				}
			}
			// Compare the resolved embedded receiver's effective mutability
			// against the method's declared receiver type.
			actRecv := recvCur
			if !pathMut {
				actRecv = ROProject(actRecv)
			} else if recvCur == xt && (recvCur.Kind() == PointerKind || recvCur.Kind() == SliceKind || recvCur.Kind() == MapKind || recvCur.Kind() == InterfaceKind) {
				actRecv = WithMut(recvCur)
			}
			if _, wantPtr := baseOf(recvDecl).(*PointerType); wantPtr {
				if _, isPtr := baseOf(actRecv).(*PointerType); !isPtr {
					actRecv = &PointerType{Elt: actRecv, Mut: pathMut}
				}
			} else if actP, isPtr := baseOf(actRecv).(*PointerType); isPtr {
				actRecv = actP.Elt
				if !pathMut {
					actRecv = ROProject(actRecv)
				}
			}
			if !v3TypeMutCompat(store, actRecv, recvDecl, false, nil) {
				return im.Name, "has incompatible mut receiver qualifier", true
			}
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

// v3FuncMarksCompat compares the marks inside two func types of one shape.
// For a func value they must be equal: a looser view (`func() mut *T` held as
// `func() *T`) could be undone through `any`. A method measured against an
// interface (variant) may take less and return more than the interface asks.
func v3FuncMarksCompat(store Store, actF, expF *FuncType, variant bool, seen map[v3CompatKey]bool) bool {
	if len(actF.Params) != len(expF.Params) || len(actF.Results) != len(expF.Results) {
		return true
	}
	for i := range expF.Params {
		ep, ap := expF.Params[i].Type, actF.Params[i].Type
		if !v3TypeMutCompat(store, ep, ap, false, seen) ||
			(!variant && !v3TypeMutCompat(store, ap, ep, false, seen)) {
			return false
		}
	}
	for i := range expF.Results {
		er, ar := expF.Results[i].Type, actF.Results[i].Type
		if !v3TypeMutCompat(store, ar, er, false, seen) ||
			(!variant && !v3TypeMutCompat(store, er, ar, false, seen)) {
			return false
		}
	}
	return true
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
		if expMut && !actMut && cannotEnterMutIface(store, actual) {
			return false
		}
		if len(expIt.Methods) == 0 {
			if expMut && containsROClonedDeclared(actual) {
				return false
			}
			return true
		}
		if actIt, actIface := baseOf(actual).(*InterfaceType); actIface {
			// `mut I` narrows to a plain interface (ADR §3.1); a writable holder
			// stays invariant, as its callers check both directions.
			for i := range expIt.Methods {
				im := &expIt.Methods[i]
				for j := range actIt.Methods {
					am := &actIt.Methods[j]
					if am.Name == im.Name && (isUpper(string(am.Name)) || am.originPkg(actIt.PkgPath) == im.originPkg(expIt.PkgPath)) {
						// A 0.10 read-only interface method can only be satisfied
						// by another 0.10 read-only method (never by mut or 0.9 unknown).
						if im.MutRecv == IfaceMethodRead && am.MutRecv != IfaceMethodRead {
							return false
						}
						// A plain 0.10 interface skips receiver/hiding checks on its
						// `mut M(...)` methods (uncallable on plain I), so it must not
						// convert into a 0.9 (IfaceMethodUnknown) interface where those
						// methods would become callable again.
						if !actMut && im.MutRecv == IfaceMethodUnknown && am.MutRecv == IfaceMethodMut {
							return false
						}
						af, aok := baseOf(am.Type).(*FuncType)
						ef, eok := baseOf(im.Type).(*FuncType)
						if aok && eok && !v3FuncMarksCompat(store, af, ef, true, seen) {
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

	if isMutFuncType(actual) && !isMutFuncType(expected) {
		return false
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
				v3TypeMutCompat(store, expB.Elt, actP.Elt, false, seen) &&
				v3SameMarks(actP.Elt, expB.Elt, nil)
		}
		return v3TypeMutCompat(store, actP.Elt, expB.Elt, true, seen)
	case *SliceType:
		actS, ok := baseOf(actual).(*SliceType)
		if !ok {
			return true
		}
		if expMut {
			return v3TypeMutCompat(store, actS.Elt, expB.Elt, false, seen) &&
				v3TypeMutCompat(store, expB.Elt, actS.Elt, false, seen) &&
				v3SameMarks(actS.Elt, expB.Elt, nil)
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
				v3TypeMutCompat(store, expB.Value, actM.Value, false, seen) &&
				v3SameMarks(actM.Key, expB.Key, nil) && v3SameMarks(actM.Value, expB.Value, nil)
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
		return !ok || v3FuncMarksCompat(store, actF, expB, false, seen)
	default:
		return true
	}
}

// v3SameMarks reports whether a and b, of one shape, carry the same mut and
// scoped marks at every depth. Two writable aliases must agree on all of them,
// below a read-only level too, or static and stored types disagree (§6.2).
func v3SameMarks(a, b Type, seen map[[2]Type]bool) bool {
	if a == nil || b == nil || a == b {
		return true
	}
	if seen == nil {
		seen = make(map[[2]Type]bool, 4)
	}
	k := [2]Type{a, b}
	if seen[k] {
		return true
	}
	seen[k] = true
	if IsMutType(a) != IsMutType(b) || IsScopedType(a) != IsScopedType(b) {
		return false
	}
	switch at := baseOf(a).(type) {
	case *PointerType, *SliceType, *ArrayType:
		switch baseOf(b).(type) {
		case *PointerType, *SliceType, *ArrayType:
			return v3SameMarks(at.Elem(), baseOf(b).Elem(), seen)
		}
	case *MapType:
		if bt, ok := baseOf(b).(*MapType); ok {
			return v3SameMarks(at.Key, bt.Key, seen) && v3SameMarks(at.Value, bt.Value, seen)
		}
	case *StructType:
		if bt, ok := baseOf(b).(*StructType); ok && len(at.Fields) == len(bt.Fields) {
			for i := range at.Fields {
				if !v3SameMarks(at.Fields[i].Type, bt.Fields[i].Type, seen) {
					return false
				}
			}
		}
	case *FuncType:
		if bt, ok := baseOf(b).(*FuncType); ok && len(at.Params) == len(bt.Params) && len(at.Results) == len(bt.Results) {
			for i := range at.Params {
				if !v3SameMarks(at.Params[i].Type, bt.Params[i].Type, seen) {
					return false
				}
			}
			for i := range at.Results {
				if !v3SameMarks(at.Results[i].Type, bt.Results[i].Type, seen) {
					return false
				}
			}
		}
	case *InterfaceType:
		if bt, ok := baseOf(b).(*InterfaceType); ok {
			for i := range at.Methods {
				am := &at.Methods[i]
				for j := range bt.Methods {
					bm := &bt.Methods[j]
					if am.Name == bm.Name && (isUpper(string(am.Name)) || am.originPkg(at.PkgPath) == bm.originPkg(bt.PkgPath)) {
						if am.MutRecv != bm.MutRecv || !v3SameMarks(am.Type, bm.Type, seen) {
							return false
						}
						break
					}
				}
			}
		}
	}
	return true
}
