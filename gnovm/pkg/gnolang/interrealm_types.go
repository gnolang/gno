package gnolang

// Interrealm v3 static type predicates and projections.
//
// The marks (Mut, Scoped) are saved with a stored value's type, left out when
// false, and are not part of the TypeID.

// IsMutType reports whether t is directly qualified as mutable (`mut *T`,
// `mut []T`, `mut map[K]V`, `mut I`, `mut any`, or a `mut`-qualified named
// reference/interface type).
func IsMutType(t Type) bool {
	if t == nil {
		return false
	}
	switch ct := t.(type) {
	case *PointerType:
		return ct.Mut
	case *SliceType:
		return ct.Mut
	case *MapType:
		return ct.Mut
	case *InterfaceType:
		return ct.Mut
	case *FuncType:
		return ct.Mut
	case *DeclaredType:
		if ct.isMut {
			return true
		}
		return IsMutType(ct.Base)
	default:
		return false
	}
}

// IsScopedType reports whether t is directly a non-escaping scoped type:
// either `realm` (or an interface embedding `realm`) or `scoped func(...)`.
func IsScopedType(t Type) bool {
	if t == nil {
		return false
	}
	if t == gRealmType {
		return true
	}
	switch ct := t.(type) {
	case *FuncType:
		return ct.Scoped
	case *InterfaceType:
		for i := range ct.Methods {
			if ct.Methods[i].Name == ".seal" {
				return true
			}
		}
		return false
	case *DeclaredType:
		return IsScopedType(ct.Base)
	default:
		return false
	}
}

// canBeMut reports whether `mut` can qualify t; a declared type still being
// declared is let through, and its use is checked once it is complete.
func canBeMut(t Type) bool {
	if dt, ok := t.(*DeclaredType); ok {
		if dt.Base == nil || dt.Canonical().declaring {
			return true
		}
		t = dt.Base
	}
	switch ct := t.(type) {
	case *PointerType, *SliceType, *MapType, *InterfaceType:
		return true
	case *FuncType:
		return !ct.Scoped && !ct.IsCrossing()
	}
	return false
}

// WithMut returns a shallow clone of t marked with isMut = true.
// It never mutates the input type in place (protecting shared singletons like
// uverse `any` and canonical `*DeclaredType`s).
func WithMut(t Type) Type {
	if t == nil {
		return nil
	}
	switch ct := t.(type) {
	case *PointerType:
		if ct.Mut {
			return ct
		}
		cp := *ct
		cp.Mut = true
		return &cp
	case *SliceType:
		if ct.Mut {
			return ct
		}
		cp := *ct
		cp.Mut = true
		return &cp
	case *MapType:
		if ct.Mut {
			return ct
		}
		cp := *ct
		cp.Mut = true
		return &cp
	case *InterfaceType:
		if ct.Mut {
			return ct
		}
		cp := *ct
		cp.Mut = true
		return &cp
	case *FuncType:
		if ct.Mut {
			return ct
		}
		cp := *ct
		cp.Mut, cp.roFromMut = true, false
		return &cp
	case *DeclaredType:
		if ct.isMut {
			return ct
		}
		cp := *ct
		cp.isMut = true
		cp.orig = ct.Canonical()
		cp.Base = WithMut(ct.Base)
		cp.mutClones = nil
		cp.declaring = false
		if c := cp.orig; c.declaring {
			c.mutClones = append(c.mutClones, &cp)
		}
		return &cp
	default:
		return t
	}
}

// refreshMutClones re-copies the now complete declaration dt into the mut
// clones taken while it was a placeholder (e.g. `type L []mut L`).
func refreshMutClones(dt *DeclaredType, clones []*DeclaredType) {
	for _, c := range clones {
		*c = *dt
		c.isMut = true
		c.orig = dt
		c.Base = WithMut(dt.Base)
	}
}

// ROProject computes the deep (transitive) read-only projection ro(τ) of t,
// stripping `mut` recursively through pointers, slices, maps, interfaces,
// arrays, structs, and declared types. Cycle-safe via memoization.
func ROProject(t Type) Type {
	if t == nil {
		return nil
	}
	if !ContainsMutType(t) {
		return t
	}
	return roProject(t, map[Type]Type{})
}

func roProject(t Type, seen map[Type]Type) Type {
	if t == nil {
		return nil
	}
	if cached, ok := seen[t]; ok {
		return cached
	}
	switch ct := t.(type) {
	case *PointerType:
		cp := *ct
		cp.Mut = false
		seen[t] = &cp
		cp.Elt = roProject(ct.Elt, seen)
		return &cp
	case *SliceType:
		cp := *ct
		cp.Mut = false
		seen[t] = &cp
		cp.Elt = roProject(ct.Elt, seen)
		return &cp
	case *ArrayType:
		cp := *ct
		seen[t] = &cp
		cp.Elt = roProject(ct.Elt, seen)
		return &cp
	case *MapType:
		cp := *ct
		cp.Mut = false
		seen[t] = &cp
		cp.Key = roProject(ct.Key, seen)
		cp.Value = roProject(ct.Value, seen)
		return &cp
	case *InterfaceType:
		cp := *ct
		if ct.Mut && len(ct.Methods) > 0 {
			cp.roFromMut = true
		}
		cp.Mut = false
		seen[t] = &cp
		return &cp
	case *FuncType:
		if !ct.Mut {
			return t
		}
		cp := *ct
		cp.Mut, cp.roFromMut = false, true
		seen[t] = &cp
		return &cp
	case *StructType:
		cp := *ct
		cp.Fields = make([]FieldType, len(ct.Fields))
		seen[t] = &cp
		for i, f := range ct.Fields {
			f.Type = roProject(f.Type, seen)
			cp.Fields[i] = f
		}
		return &cp
	case *DeclaredType:
		// A read-only view of a named mut interface stays marked (roFromMut on
		// its base), as an unnamed one does: its value may need a mut receiver.
		// So does one of a named mut func, which may not be called.
		it, _ := ct.Base.(*InterfaceType)
		if ct.orig != nil && !isMutFuncType(ct.Base) && !(it != nil && (it.Mut || it.roFromMut) && len(it.Methods) > 0) {
			// A `mut`-cloned DeclaredType projects back to its canonical
			// read-only DeclaredType (unless the canonical Base itself
			// contains mut fields).
			if !ContainsMutType(ct.orig) {
				seen[t] = ct.orig
				return ct.orig
			}
		}
		cp := *ct
		cp.isMut = false
		cp.orig = ct.Canonical()
		seen[t] = &cp
		cp.Base = roProject(ct.Base, seen)
		return &cp
	default:
		return t
	}
}

// ContainsMutType reports whether t is `mut` or transitively contains any `mut`
// qualifier (including inside struct fields, array/slice/map elements, pointer
// targets, or function parameter/result types). Used to enforce Law B1.
func ContainsMutType(t Type) bool {
	return containsMutType(t, map[Type]bool{})
}

func containsMutType(t Type, seen map[Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	seen[t] = true
	switch ct := t.(type) {
	case *PointerType:
		return ct.Mut || containsMutType(ct.Elt, seen)
	case *SliceType:
		return ct.Mut || containsMutType(ct.Elt, seen)
	case *ArrayType:
		return containsMutType(ct.Elt, seen)
	case *MapType:
		return ct.Mut || containsMutType(ct.Key, seen) || containsMutType(ct.Value, seen)
	case *InterfaceType:
		if ct.Mut {
			return true
		}
		for i := range ct.Methods {
			if containsMutType(ct.Methods[i].Type, seen) {
				return true
			}
		}
		return false
	case *StructType:
		for i := range ct.Fields {
			if containsMutType(ct.Fields[i].Type, seen) {
				return true
			}
		}
		return false
	case *FuncType:
		if ct.Mut {
			return true
		}
		for i := range ct.Params {
			if containsMutType(ct.Params[i].Type, seen) {
				return true
			}
		}
		for i := range ct.Results {
			if containsMutType(ct.Results[i].Type, seen) {
				return true
			}
		}
		return false
	case *DeclaredType:
		return ct.isMut || containsMutType(ct.Base, seen)
	default:
		return false
	}
}

// ContainsBoundaryMutType reports whether a value of type t exposes any
// writable (`mut`) capability across a realm boundary (Law B1). Unlike
// ContainsMutType, it ignores `mut` on data reached through a read-only
// pointer, slice, or map (*T, []T, map[K]V), because deep ROProject strips
// it there; a func type keeps its signature, so its marks count anywhere.
func ContainsBoundaryMutType(t Type) bool {
	return containsBoundaryMutType(t, false, map[boundaryMutKey]bool{})
}

type boundaryMutKey struct {
	t      Type
	viewed bool
}

// containsBoundaryMutType walks t; viewed says t is read through a read-only
// reference, where only func signatures still carry mut.
func containsBoundaryMutType(t Type, viewed bool, seen map[boundaryMutKey]bool) bool {
	k := boundaryMutKey{t, viewed}
	if t == nil || seen[k] {
		return false
	}
	seen[k] = true
	switch ct := t.(type) {
	case *PointerType:
		return (ct.Mut && !viewed) || containsBoundaryMutType(ct.Elt, true, seen)
	case *SliceType:
		return (ct.Mut && !viewed) || containsBoundaryMutType(ct.Elt, true, seen)
	case *MapType:
		return (ct.Mut && !viewed) || containsBoundaryMutType(ct.Key, true, seen) ||
			containsBoundaryMutType(ct.Value, true, seen)
	case *ArrayType:
		return containsBoundaryMutType(ct.Elt, viewed, seen)
	case *InterfaceType:
		if ct.Mut && !viewed {
			return true
		}
		for i := range ct.Methods {
			mt := ct.Methods[i].Type
			if mft, ok := mt.(*FuncType); ok {
				// A method taking mut works on its caller's data; it grants none.
				mt = &FuncType{Results: mft.Results}
			}
			if containsBoundaryMutType(mt, false, seen) {
				return true
			}
		}
		return false
	case *StructType:
		for i := range ct.Fields {
			if containsBoundaryMutType(ct.Fields[i].Type, viewed, seen) {
				return true
			}
		}
		return false
	case *FuncType:
		if ct.Mut && !viewed {
			return true
		}
		for i := range ct.Params {
			if containsBoundaryMutType(ct.Params[i].Type, false, seen) {
				return true
			}
		}
		for i := range ct.Results {
			if containsBoundaryMutType(ct.Results[i].Type, false, seen) {
				return true
			}
		}
		return false
	case *DeclaredType:
		return (ct.isMut && !viewed) || containsBoundaryMutType(ct.Base, viewed, seen)
	default:
		return false
	}
}

// IsEscapableType reports whether a value of type t may escape its lexical
// call frame (Esc(τ) in the ADR). Returns false iff t is or transitively
// contains `realm` or `scoped func(...)`.
func IsEscapableType(t Type) bool {
	return !containsNonEscapable(t, map[Type]bool{})
}

func containsNonEscapable(t Type, seen map[Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	if IsScopedType(t) {
		return true
	}
	seen[t] = true
	switch ct := t.(type) {
	case *PointerType:
		return containsNonEscapable(ct.Elt, seen)
	case *SliceType:
		return containsNonEscapable(ct.Elt, seen)
	case *ArrayType:
		return containsNonEscapable(ct.Elt, seen)
	case *MapType:
		return containsNonEscapable(ct.Key, seen) || containsNonEscapable(ct.Value, seen)
	case *StructType:
		if ct.PkgPath == "testing" {
			// testing.T holds an unexported test-harness `cur` field inaccessible
			// outside package testing; user *_test.gno helpers/closures may capture *testing.T.
			return false
		}
		for i := range ct.Fields {
			if containsNonEscapable(ct.Fields[i].Type, seen) {
				return true
			}
		}
		return false
	case *FuncType:
		if ct.Scoped {
			return true
		}
		// Parameters are contravariant inputs (not stored inside the function
		// value), so a non-scoped function taking `*testing.T` or `scoped func()`
		// does not hold a scoped capability; only `ct.isScoped` or non-escapable
		// results make a function type non-escapable.
		for i := range ct.Results {
			if containsNonEscapable(ct.Results[i].Type, seen) {
				return true
			}
		}
		return false
	case *InterfaceType:
		for i := range ct.Methods {
			if mft, ok := baseOf(ct.Methods[i].Type).(*FuncType); ok {
				for j := range mft.Results {
					if containsNonEscapable(mft.Results[j].Type, seen) {
						return true
					}
				}
			}
		}
		return false
	case *DeclaredType:
		return containsNonEscapable(ct.Base, seen)
	default:
		return false
	}
}

// ContainsBoundaryScopedType reports whether t exposes a scoped/realm capability
// across a realm boundary (Law B2): anything non-escapable, plus non-crossing
// function types taking scoped/realm parameters (e.g. `func(scoped func())`,
// `func(int, realm)`) and interface methods taking non-lent scoped/realm
// parameters. A plain interface method taking a lent callback (`scoped func`
// with plain params/results, such as `rotree.IReadOnlyTree.Iterate`) is allowed.
func ContainsBoundaryScopedType(t Type) bool {
	return containsBoundaryScopedType(t, map[Type]bool{})
}

func containsBoundaryScopedType(t Type, seen map[Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	if IsScopedType(t) {
		return true
	}
	seen[t] = true
	switch ct := t.(type) {
	case *PointerType:
		return containsBoundaryScopedType(ct.Elt, seen)
	case *SliceType:
		return containsBoundaryScopedType(ct.Elt, seen)
	case *ArrayType:
		return containsBoundaryScopedType(ct.Elt, seen)
	case *MapType:
		return containsBoundaryScopedType(ct.Key, seen) || containsBoundaryScopedType(ct.Value, seen)
	case *StructType:
		if ct.PkgPath == "testing" {
			return false
		}
		for i := range ct.Fields {
			if containsBoundaryScopedType(ct.Fields[i].Type, seen) {
				return true
			}
		}
		return false
	case *FuncType:
		if ct.Scoped {
			return true
		}
		start := 0
		if ct.IsCrossing() {
			start = 1
		}
		for i := start; i < len(ct.Params); i++ {
			if containsBoundaryScopedType(ct.Params[i].Type, seen) {
				return true
			}
		}
		for i := range ct.Results {
			if containsBoundaryScopedType(ct.Results[i].Type, seen) {
				return true
			}
		}
		return false
	case *InterfaceType:
		for i := range ct.Methods {
			if mft, ok := baseOf(ct.Methods[i].Type).(*FuncType); ok {
				start := 0
				if mft.IsCrossing() {
					start = 1
				}
				for j := start; j < len(mft.Params); j++ {
					pt := mft.Params[j].Type
					if containsBoundaryScopedType(pt, seen) && plainIfaceParamNeedsMut(pt) {
						return true
					}
				}
				for j := range mft.Results {
					if containsBoundaryScopedType(mft.Results[j].Type, seen) {
						return true
					}
				}
			}
		}
		return false
	case *DeclaredType:
		return containsBoundaryScopedType(ct.Base, seen)
	default:
		return false
	}
}

// containsROClonedDeclared reports whether t is or transitively contains an
// ROProject-cloned *DeclaredType (orig != nil && !isMut). Such clones exist
// only in static v3 checking and must never leak into `mut any`.
func containsROClonedDeclared(t Type) bool {
	return containsROClonedDeclaredSeen(t, map[Type]bool{})
}

func containsROClonedDeclaredSeen(t Type, seen map[Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	seen[t] = true
	switch ct := t.(type) {
	case *DeclaredType:
		if ct.orig != nil && !ct.isMut {
			return true
		}
		return containsROClonedDeclaredSeen(ct.Base, seen)
	case *PointerType:
		return containsROClonedDeclaredSeen(ct.Elt, seen)
	case *SliceType:
		return containsROClonedDeclaredSeen(ct.Elt, seen)
	case *ArrayType:
		return containsROClonedDeclaredSeen(ct.Elt, seen)
	case *MapType:
		return containsROClonedDeclaredSeen(ct.Key, seen) || containsROClonedDeclaredSeen(ct.Value, seen)
	case *StructType:
		for i := range ct.Fields {
			if containsROClonedDeclaredSeen(ct.Fields[i].Type, seen) {
				return true
			}
		}
		return false
	case *FuncType:
		for i := range ct.Params {
			if containsROClonedDeclaredSeen(ct.Params[i].Type, seen) {
				return true
			}
		}
		for i := range ct.Results {
			if containsROClonedDeclaredSeen(ct.Results[i].Type, seen) {
				return true
			}
		}
		return false
	case *InterfaceType:
		for i := range ct.Methods {
			if containsROClonedDeclaredSeen(ct.Methods[i].Type, seen) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// isPlainNonMutFunc reports whether t is a plain (non-mut, non-roFromMut,
// non-scoped) function type whose methods, if named, belong to a checked 0.10
// package. Such types carry no mutable captured state (like primitives) and may
// satisfy `mut I` / `mut any` (e.g., `writerFunc` / `http.HandlerFunc`).
func isPlainNonMutFunc(store Store, t Type) bool {
	ft, ok := baseOf(t).(*FuncType)
	if !ok || ft.Mut || ft.roFromMut || ft.Scoped {
		return false
	}
	if dt, ok := t.(*DeclaredType); ok && dt.PkgPath != "" && !isPackageV3(store, dt.PkgPath) {
		return false
	}
	return true
}

// cannotEnterMutIface reports whether a non-mut value of type t cannot enter a
// `mut` interface (`mut I` / `mut any`). Reference types (`canBeMut`) must be
// `mut` themselves (except plain non-roFromMut 0.10/unnamed funcs, which carry
// no mutable state and cannot widen to `mut func`); non-escapable (`scoped` /
// `realm`) values cannot box; RO-projected declared types
// (`containsROClonedDeclared`) have lost inner `mut` marks; and unnamed
// structs/arrays holding any non-`mut` reference type (e.g. `struct{ *T }`,
// `[1]*T`, `struct{ a any }`) could be a read-only projection or covariant view
// of `struct{ mut *T }`, whose runtime TypedValue.T still carries `mut`.
func cannotEnterMutIface(store Store, t Type) bool {
	return cannotEnterMutIfaceSeen(store, t, map[Type]bool{})
}

func cannotEnterMutIfaceSeen(store Store, t Type, seen map[Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	if !IsEscapableType(t) {
		return true
	}
	if canBeMut(t) {
		if isPlainNonMutFunc(store, t) {
			return containsROClonedDeclared(t)
		}
		return !IsMutType(t)
	}
	if containsROClonedDeclared(t) {
		return true
	}
	seen[t] = true
	switch ct := t.(type) {
	case *DeclaredType:
		// Non-projected named struct/array (orig == nil): its runtime
		// TypedValue.T is the canonical declaration, so plain fields stay plain.
		return false
	case *StructType:
		for i := range ct.Fields {
			if cannotEnterMutIfaceSeen(store, ct.Fields[i].Type, seen) {
				return true
			}
		}
	case *ArrayType:
		return cannotEnterMutIfaceSeen(store, ct.Elt, seen)
	}
	return false
}

// IsRealmPinned reports whether t is or holds by value a `struct` or `[N]T`
// defined in a realm `/r/R` (Rule R3). If so, it returns (true, realmPkgPath).
//
// Note: pointer indirection (`*R.S`) stops the value-containment walk because
// external code is permitted to hold `*R.S` pointers, just not construct or
// copy `R.S` by value. Defined types wrapping a realm struct/array
// (`type Evil R.Struct`) ARE caught because `DeclaredType.Base` preserves the
// underlying `StructType.PkgPath` (or `ArrayType` element).
func IsRealmPinned(t Type) (bool, string) {
	return isRealmPinned(t, map[Type]bool{})
}

func isRealmPinned(t Type, seen map[Type]bool) (bool, string) {
	if t == nil || seen[t] {
		return false, ""
	}
	seen[t] = true
	switch ct := t.(type) {
	case *DeclaredType:
		// Check ct.Base first so `type Evil vault.Vault` in `/r/eve/attack`
		// reports `vault`'s realm path rather than `eve`'s.
		if pinned, rpath := isRealmPinned(ct.Base, seen); pinned {
			return true, rpath
		}
		// A named array type (`type Arr [4]int`) declared directly in `/r/R`
		// is pinned to R even though its element type is not realm-pinned.
		if IsRealmPath(ct.PkgPath) {
			switch ct.Base.(type) {
			case *StructType, *ArrayType:
				return true, ct.PkgPath
			}
		}
		return false, ""
	case *StructType:
		// Check fields first so a struct in `/r/eve` embedding `/r/alice.Vault`
		// reports the foreign realm.
		for i := range ct.Fields {
			if pinned, rpath := isRealmPinned(ct.Fields[i].Type, seen); pinned && rpath != ct.PkgPath {
				return true, rpath
			}
		}
		if IsRealmPath(ct.PkgPath) {
			return true, ct.PkgPath
		}
		for i := range ct.Fields {
			if pinned, rpath := isRealmPinned(ct.Fields[i].Type, seen); pinned {
				return true, rpath
			}
		}
		return false, ""
	case *ArrayType:
		return isRealmPinned(ct.Elt, seen)
	default:
		return false, ""
	}
}

// ForeignRealmPinnedType checks whether t (or any element/value/field type
// stored by value inside t, such as `[]R.S` or `map[K]R.S`) contains a
// realm-pinned value type from a realm other than callerPkgPath.
func ForeignRealmPinnedType(t Type, callerPkgPath string) (bool, string) {
	return foreignRealmPinned(t, callerPkgPath, map[Type]bool{})
}

func foreignRealmPinned(t Type, callerPkgPath string, seen map[Type]bool) (bool, string) {
	if t == nil || seen[t] {
		return false, ""
	}
	seen[t] = true
	switch ct := t.(type) {
	case *SliceType:
		return foreignRealmPinned(ct.Elt, callerPkgPath, seen)
	case *ArrayType:
		return foreignRealmPinned(ct.Elt, callerPkgPath, seen)
	case *MapType:
		if bad, rpath := foreignRealmPinned(ct.Key, callerPkgPath, seen); bad {
			return true, rpath
		}
		return foreignRealmPinned(ct.Value, callerPkgPath, seen)
	case *StructType:
		if IsRealmPath(ct.PkgPath) && ct.PkgPath != callerPkgPath {
			return true, ct.PkgPath
		}
		for i := range ct.Fields {
			if bad, rpath := foreignRealmPinned(ct.Fields[i].Type, callerPkgPath, seen); bad {
				return true, rpath
			}
		}
		return false, ""
	case *DeclaredType:
		if bad, rpath := foreignRealmPinned(ct.Base, callerPkgPath, seen); bad {
			return true, rpath
		}
		if IsRealmPath(ct.PkgPath) && ct.PkgPath != callerPkgPath {
			switch ct.Base.(type) {
			case *StructType, *ArrayType:
				return true, ct.PkgPath
			}
		}
		return false, ""
	default:
		// *R.S is allowed! Pointers do not copy or construct R.S by value.
		return false, ""
	}
}

// IsCrossableType reports whether t satisfies Crossable(τ) for a realm
// boundary owned by pkgPath: Esc(τ), contains no `mut`, and contains no
// foreign realm-pinned value type.
func IsCrossableType(t Type, pkgPath string) bool {
	if !IsEscapableType(t) {
		return false
	}
	if ContainsBoundaryMutType(t) {
		return false
	}
	if bad, _ := ForeignRealmPinnedType(t, pkgPath); bad {
		return false
	}
	return true
}

// qualTypeString is t.String() with its mut and scoped qualifiers, for
// refusal messages; String() leaves them out.
func qualTypeString(t Type) string {
	if t == nil {
		return "<nil>"
	}
	return boundedText(maxTypeTextBytes, func(mw *meteredWriter) {
		mw.quals = true
		writeType(mw, t)
	})
}

func writeTypeQual(w *meteredWriter, t Type) {
	switch ct := t.(type) {
	case *PointerType, *SliceType, *MapType, *InterfaceType:
		if IsMutType(ct) {
			w.WriteString("mut ")
		}
	case *DeclaredType:
		if ct.isMut {
			w.WriteString("mut ")
		} else if ct.orig != nil && ct.orig != ct {
			w.WriteString("read-only ") // ROProject clone: same name, fields lose mut
		}
	case *FuncType:
		switch {
		case ct.Scoped:
			w.WriteString("scoped ")
		case ct.Mut:
			w.WriteString("mut ")
		case ct.roFromMut:
			w.WriteString("read-only mut ")
		}
	}
}

// isMutFuncType reports whether t is a func whose call changes its own state,
// or a read-only view of one. Unlike a pointer, such a func must keep its mark:
// a plain `func()` would not show that calling it writes. Nor may a plain func
// gain it: `any` or gno 0.9 code may have hidden that it has state (as D4).
func isMutFuncType(t Type) bool {
	ft, ok := baseOf(t).(*FuncType)
	return ok && (ft.Mut || ft.roFromMut)
}

// isLentCallbackType reports whether t is a scoped func type whose own
// parameters and results are all escapable: a callback its receiver can only
// call, which carries no realm ticket and hands back nothing scoped.
func isLentCallbackType(t Type) bool {
	ft, ok := baseOf(t).(*FuncType)
	if !ok || !ft.Scoped {
		return false
	}
	for i := range ft.Params {
		if !IsEscapableType(ft.Params[i].Type) {
			return false
		}
	}
	for i := range ft.Results {
		if !IsEscapableType(ft.Results[i].Type) {
			return false
		}
	}
	return true
}

// plainIfaceParamNeedsMut reports whether a non-crossing interface method
// with a parameter of type pt may only be called through a mut interface: pt
// carries a realm, a scoped value other than a lent callback, or a func taking mut.
func plainIfaceParamNeedsMut(pt Type) bool {
	return (!IsEscapableType(pt) && !isLentCallbackType(pt)) || containsBoundaryMutType(pt, true, map[boundaryMutKey]bool{})
}
