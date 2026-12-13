package gnolang

// Interrealm v3 static type predicates and projections.
//
// All qualifier flags (isMut, isScoped) are unexported on the runtime Type
// structs so they have zero impact on Amino/pb3 persistence or runtime TypeID.

// IsMutType reports whether t is directly qualified as mutable (`mut *T`,
// `mut []T`, `mut map[K]V`, `mut I`, `mut any`, or a `mut`-qualified named
// reference/interface type).
func IsMutType(t Type) bool {
	if t == nil {
		return false
	}
	switch ct := t.(type) {
	case *PointerType:
		return ct.isMut
	case *SliceType:
		return ct.isMut
	case *MapType:
		return ct.isMut
	case *InterfaceType:
		return ct.isMut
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
		return ct.isScoped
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

// WithMut returns a shallow clone of t marked with isMut = true.
// It never mutates the input type in place (protecting shared singletons like
// uverse `any` and canonical `*DeclaredType`s).
func WithMut(t Type) Type {
	if t == nil {
		return nil
	}
	switch ct := t.(type) {
	case *PointerType:
		if ct.isMut {
			return ct
		}
		cp := *ct
		cp.isMut = true
		return &cp
	case *SliceType:
		if ct.isMut {
			return ct
		}
		cp := *ct
		cp.isMut = true
		return &cp
	case *MapType:
		if ct.isMut {
			return ct
		}
		cp := *ct
		cp.isMut = true
		return &cp
	case *InterfaceType:
		if ct.isMut {
			return ct
		}
		cp := *ct
		cp.isMut = true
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
		cp.isMut = false
		seen[t] = &cp
		cp.Elt = roProject(ct.Elt, seen)
		return &cp
	case *SliceType:
		cp := *ct
		cp.isMut = false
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
		cp.isMut = false
		seen[t] = &cp
		cp.Key = roProject(ct.Key, seen)
		cp.Value = roProject(ct.Value, seen)
		return &cp
	case *InterfaceType:
		cp := *ct
		if ct.isMut && len(ct.Methods) > 0 {
			cp.roFromMut = true
		}
		cp.isMut = false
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
		if ct.orig != nil {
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
		return ct.isMut || containsMutType(ct.Elt, seen)
	case *SliceType:
		return ct.isMut || containsMutType(ct.Elt, seen)
	case *ArrayType:
		return containsMutType(ct.Elt, seen)
	case *MapType:
		return ct.isMut || containsMutType(ct.Key, seen) || containsMutType(ct.Value, seen)
	case *InterfaceType:
		if ct.isMut {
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

// unnamedMutEmbed reports whether t is an unnamed struct, or a pointer to one,
// that embeds a mut field. A stored value's type does not keep that mut, so
// the methods it promotes stop matching a mut interface once read back.
func unnamedMutEmbed(t Type) bool {
	if pt, ok := t.(*PointerType); ok {
		t = pt.Elt
	}
	st, ok := t.(*StructType)
	if !ok {
		return false
	}
	for i := range st.Fields {
		if st.Fields[i].Embedded && IsMutType(st.Fields[i].Type) {
			return true
		}
	}
	return false
}

// ContainsBoundaryMutType reports whether a value of type t exposes any
// writable (`mut`) capability across a realm boundary (Law B1). Unlike
// ContainsMutType, it does not recurse past a read-only pointer, slice, or
// map (*T, []T, map[K]V), because deep ROProject strips `mut` on every field
// or element accessed through a read-only reference.
func ContainsBoundaryMutType(t Type) bool {
	return containsBoundaryMutType(t, map[Type]bool{})
}

func containsBoundaryMutType(t Type, seen map[Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	seen[t] = true
	switch ct := t.(type) {
	case *PointerType:
		return ct.isMut
	case *SliceType:
		return ct.isMut
	case *MapType:
		return ct.isMut
	case *ArrayType:
		return containsBoundaryMutType(ct.Elt, seen)
	case *InterfaceType:
		if ct.isMut {
			return true
		}
		for i := range ct.Methods {
			if containsBoundaryMutType(ct.Methods[i].Type, seen) {
				return true
			}
		}
		return false
	case *StructType:
		for i := range ct.Fields {
			if containsBoundaryMutType(ct.Fields[i].Type, seen) {
				return true
			}
		}
		return false
	case *FuncType:
		for i := range ct.Params {
			if containsBoundaryMutType(ct.Params[i].Type, seen) {
				return true
			}
		}
		for i := range ct.Results {
			if containsBoundaryMutType(ct.Results[i].Type, seen) {
				return true
			}
		}
		return false
	case *DeclaredType:
		return ct.isMut || containsBoundaryMutType(ct.Base, seen)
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
		if ct.isScoped {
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
	case *DeclaredType:
		return containsNonEscapable(ct.Base, seen)
	default:
		return false
	}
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
		if ct.isScoped {
			w.WriteString("scoped ")
		}
	}
}
