package gnolang

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/gnolang/gno/tm2/pkg/store"
)

// NOTE: TypeID() implementations are currently
// experimental, and will probably get replaced with
// some other system.  TypeID may become variable length,
// rather than contain a single Hashlet.

// ----------------------------------------
// (runtime) Type

type Type interface {
	assertType()

	Kind() Kind     // penetrates *DeclaredType
	TypeID() TypeID // deterministic
	String() string // for dev/debugging
	Elem() Type     // for TODO... types
	GetPkgPath() string
	IsNamed() bool     // named vs unname type. property as a method
	IsImmutable() bool // immutable types
}

type TypeID string

func (tid TypeID) IsZero() bool {
	return tid == ""
}

func (tid TypeID) Bytes() []byte {
	return []byte(tid)
}

func (tid TypeID) String() string {
	return string(tid)
}

// maxTypeIDBytes refuses a type whose id would pass it. Only a declared type's
// id stops at its name, so any other id writes out everything it refers to, and
// aliases make that exponential in the source declaring it.
const maxTypeIDBytes = 16 << 10

// typeIDWriter builds a type's id, refusing before it writes past maxTypeIDBytes,
// so a list of children near the cap costs one cap and not their sum. A type read
// back from the store is not refused: only a binary without the cap could have
// written one past it, and refusing it would fail every call touching the object
// that holds it.
type typeIDWriter struct {
	buf    strings.Builder
	stored bool
}

func (w *typeIDWriter) write(parts ...string) {
	for _, part := range parts {
		if !w.stored && w.buf.Len()+len(part) > maxTypeIDBytes {
			panic(fmt.Sprintf("type too large: its identity passes %d bytes", maxTypeIDBytes))
		}
		w.buf.WriteString(part)
	}
}

func (w *typeIDWriter) typeID() TypeID {
	return typeid(w.buf.String())
}

func newTypeID(parts ...string) TypeID {
	return typeIDOf(false, parts...)
}

func typeIDOf(stored bool, parts ...string) TypeID {
	w := typeIDWriter{stored: stored}
	w.write(parts...)
	return w.typeID()
}

func typeid(s string) (tid TypeID) {
	x := TypeID(s)
	if debug {
		debug.Println("TYPEID", s)
	}
	return x
}

func typeidf(f string, args ...any) (tid TypeID) {
	fs := fmt.Sprintf(f, args...)
	x := TypeID(fs)
	if debug {
		debug.Println("TYPEID", fs)
	}
	return x
}

// Complex types are pointers, but due to the design goal
// of the language to enable mass scale persistence, we
// cannot use pointer equality to test for type equality.
// Instead, for checking equality use the TypeID.
func (PrimitiveType) assertType()  {}
func (*PointerType) assertType()   {}
func (FieldType) assertType()      {}
func (*ArrayType) assertType()     {}
func (*SliceType) assertType()     {}
func (*StructType) assertType()    {}
func (*FuncType) assertType()      {}
func (*MapType) assertType()       {}
func (*InterfaceType) assertType() {}
func (*TypeType) assertType()      {}
func (*DeclaredType) assertType()  {}
func (*PackageType) assertType()   {}
func (*ChanType) assertType()      {}
func (blockType) assertType()      {}
func (heapItemType) assertType()   {}
func (*tupleType) assertType()     {}
func (RefType) assertType()        {}

// IsImmutable
func (PrimitiveType) IsImmutable() bool    { return true }
func (*PointerType) IsImmutable() bool     { return false }
func (FieldType) IsImmutable() bool        { panic("should not happen") }
func (*ArrayType) IsImmutable() bool       { return false }
func (*SliceType) IsImmutable() bool       { return false }
func (*StructType) IsImmutable() bool      { return false }
func (*FuncType) IsImmutable() bool        { return true }
func (*MapType) IsImmutable() bool         { return false }
func (*InterfaceType) IsImmutable() bool   { return false } // preprocessor only
func (*TypeType) IsImmutable() bool        { return true }
func (dt *DeclaredType) IsImmutable() bool { return dt.Base.IsImmutable() }
func (*PackageType) IsImmutable() bool     { return false }
func (*ChanType) IsImmutable() bool        { return true }
func (blockType) IsImmutable() bool        { return false }
func (heapItemType) IsImmutable() bool     { return false }
func (*tupleType) IsImmutable() bool       { panic("should not happen") }
func (RefType) IsImmutable() bool          { panic("should not happen") }

// ----------------------------------------
// Primitive types

type PrimitiveType int

const (
	InvalidType PrimitiveType = 1 << iota
	UntypedBoolType
	BoolType
	UntypedStringType
	StringType
	IntType
	Int8Type
	Int16Type
	UntypedRuneType
	Int32Type
	Int64Type
	UintType
	Uint8Type
	DataByteType
	Uint16Type
	Uint32Type
	Uint64Type
	Float32Type
	Float64Type
	UntypedBigintType
	UntypedBigdecType
	// UintptrType
)

// Used for converting constant binary expressions.
// Smaller number means more specific.
// Spec: "If the untyped operands of a binary operation (other than a shift) are
// of different kinds, the result is of the operand's kind that appears later
// in this list: integer, rune, floating-point, complex. For example, an
// untyped integer constant divided by an untyped complex constant yields an
// untyped complex constant."
func (pt PrimitiveType) Specificity() int {
	switch pt {
	case InvalidType:
		panic("invalid type has no specificity")
	case BoolType:
		return 0
	case StringType:
		return 0
	case IntType:
		return 0
	case Int8Type:
		return 0
	case Int16Type:
		return 0
	case Int32Type:
		return 0
	case Int64Type:
		return 0
	case UintType:
		return 0
	case Uint8Type, DataByteType:
		return 0
	case Uint16Type:
		return 0
	case Uint32Type:
		return 0
	case Uint64Type:
		return 0
	case Float32Type:
		return 0
	case Float64Type:
		return 0
	case UntypedBigdecType:
		return 1
	case UntypedStringType:
		return 2
	case UntypedBigintType:
		return 2
	case UntypedRuneType:
		return 3
	case UntypedBoolType:
		return 4
	default:
		panic(fmt.Sprintf("unexpected primitive type %v", pt))
	}
}

func (pt PrimitiveType) Kind() Kind {
	switch pt {
	case InvalidType:
		panic("invalid type has no kind")
	case BoolType, UntypedBoolType:
		return BoolKind
	case StringType, UntypedStringType:
		return StringKind
	case IntType:
		return IntKind
	case Int8Type:
		return Int8Kind
	case Int16Type:
		return Int16Kind
	case Int32Type, UntypedRuneType:
		return Int32Kind
	case Int64Type:
		return Int64Kind
	case UintType:
		return UintKind
	case Uint8Type, DataByteType:
		return Uint8Kind
	case Uint16Type:
		return Uint16Kind
	case Uint32Type:
		return Uint32Kind
	case Uint64Type:
		return Uint64Kind
	case Float32Type:
		return Float32Kind
	case Float64Type:
		return Float64Kind
	case UntypedBigintType:
		return BigintKind
	case UntypedBigdecType:
		return BigdecKind
	default:
		panic(fmt.Sprintf("unexpected primitive type %v", pt))
	}
}

func (pt PrimitiveType) TypeID() TypeID {
	switch pt {
	case InvalidType:
		panic("invalid type has no typeid")
	case UntypedBoolType:
		return typeid("<untyped> bool")
	case BoolType:
		return typeid("bool")
	case UntypedStringType:
		return typeid("<untyped> string")
	case StringType:
		return typeid("string")
	case IntType:
		return typeid("int")
	case Int8Type:
		return typeid("int8")
	case Int16Type:
		return typeid("int16")
	case UntypedRuneType:
		return typeid("<untyped> rune")
	case Int32Type:
		return typeid("int32")
	case Int64Type:
		return typeid("int64")
	case UintType:
		return typeid("uint")
	case Uint8Type:
		return typeid("uint8")
	case DataByteType:
		// should not be persisted...
		panic("untyped data byte type has no typeid")
	case Uint16Type:
		return typeid("uint16")
	case Uint32Type:
		return typeid("uint32")
	case Uint64Type:
		return typeid("uint64")
	case Float32Type:
		return typeid("float32")
	case Float64Type:
		return typeid("float64")
	case UntypedBigintType:
		return typeid("<untyped> bigint")
	case UntypedBigdecType:
		return typeid("<untyped> bigdec")
	default:
		panic(fmt.Sprintf("unexpected primitive type %v", pt))
	}
}

func (pt PrimitiveType) String() string {
	switch pt {
	case InvalidType:
		return string("<invalid type>")
	case UntypedBoolType:
		return string("<untyped> bool")
	case BoolType:
		return string("bool")
	case UntypedStringType:
		return string("<untyped> string")
	case StringType:
		return string("string")
	case IntType:
		return string("int")
	case Int8Type:
		return string("int8")
	case Int16Type:
		return string("int16")
	case UntypedRuneType:
		return string("<untyped> int32")
	case Int32Type:
		return string("int32")
	case Int64Type:
		return string("int64")
	case UintType:
		return string("uint")
	case Uint8Type:
		return string("uint8")
	case DataByteType:
		return string("<databyte> uint8")
	case Uint16Type:
		return string("uint16")
	case Uint32Type:
		return string("uint32")
	case Uint64Type:
		return string("uint64")
	case Float32Type:
		return string("float32")
	case Float64Type:
		return string("float64")
	case UntypedBigintType:
		return string("<untyped> bigint")
	case UntypedBigdecType:
		return string("<untyped> bigdec")
	default:
		panic(fmt.Sprintf("unexpected primitive type %d", pt))
	}
}

func (pt PrimitiveType) Elem() Type {
	if pt.Kind() == StringKind {
		// NOTE: this is different than Go1.
		return Uint8Type
	} else {
		panic("non-string primitive types have no elements")
	}
}

func (pt PrimitiveType) GetPkgPath() string {
	return "" // XXX panic?
}

func (pt PrimitiveType) IsNamed() bool {
	return true
}

// ----------------------------------------
// Field type (partial)

type Tag string

// IfaceMethodMode records the receiver-mutability mark of an interface method
// in Gno Interrealm v3 (0.10). Stored on FieldType (outside TypeID) so warm
// and cold-reloaded types agree.
type IfaceMethodMode uint8

const (
	// IfaceMethodUnknown marks an interface method from 0.9 / unchecked code
	// (guarded at runtime by plainIfaceMutCall).
	IfaceMethodUnknown IfaceMethodMode = iota
	// IfaceMethodRead marks a 0.10 read-only interface method (callable on
	// plain I and mut I; concrete 0.10 implementations cannot have a mut receiver).
	IfaceMethodRead
	// IfaceMethodMut marks a 0.10 `mut M(...)` interface method (callable only
	// through `mut I`; concrete implementations may have a mut or read-only receiver).
	IfaceMethodMut
)

type FieldType struct {
	Name     Name
	Type     Type
	Embedded bool
	Tag      Tag
	// PkgPath is the defining package of an unexported interface method,
	// recorded when flattenInterfaceMethods hoists a method out of an
	// embedded interface (whose package may differ from the enclosing
	// interface). Empty for exported methods, struct fields, and same-package
	// methods (direct or same-package embeds); an empty value falls back to
	// the enclosing interface's PkgPath. Used to keep unexported-method
	// identity package-qualified (see ms.typeIDForPackage) and to gate
	// unexported selection and interface satisfaction (see
	// FindEmbeddedFieldType, checkImplementedBy).
	PkgPath string
	// MutRecv records per-method receiver mutability on interface methods in
	// gno 0.10 (zero for struct fields, params, results, and 0.9 interfaces).
	// Omitted from TypeID so 0.9/0.10 TypeIDs stay identical.
	MutRecv IfaceMethodMode `json:",omitempty"`
}

func (ft FieldType) Kind() Kind {
	panic("FieldType is a pseudotype of unknown kind")
}

func (ft FieldType) TypeID() TypeID {
	if ft.Name == "" {
		return newTypeID(ft.Type.TypeID().String())
	}
	return newTypeID(string(ft.Name), " ", ft.Type.TypeID().String())
}

func (ft FieldType) String() string { return BoundedTypeText(ft, maxTypeTextBytes) }

func (ft FieldType) Elem() Type {
	panic("FieldType is a pseudotype with no elements")
}

func (ft FieldType) GetPkgPath() string {
	panic("FieldType is a pseudotype with no package path")
}

func (ft FieldType) IsNamed() bool {
	panic("FieldType is a pseudotype with no property called named")
}

// ----------------------------------------
// FieldTypeList

type FieldTypeList []FieldType

// originPkg returns the method's defining package: its stamped PkgPath, or
// fallback (the enclosing interface's package) when unstamped. Same-package
// methods are left unstamped, so the fallback is the common case.
func (ft FieldType) originPkg(fallback string) string {
	if ft.PkgPath != "" {
		return ft.PkgPath
	}
	return fallback
}

// idName returns the field's identity name: an exported name is bare, an
// unexported name is qualified by the method's origin package (see originPkg).
// This keeps unexported-method identity package-scoped, matching Go, even
// after a method has been flattened out of an embedded interface from another
// package.
func (ft FieldType) idName(fallbackPkg string) string {
	if isUpper(string(ft.Name)) {
		return string(ft.Name)
	}
	return ft.originPkg(fallbackPkg) + "." + string(ft.Name)
}

// stampedName prefixes a stamped method with its origin package, so two
// same-spelled unexported methods print apart. An unstamped one stays bare,
// unlike idName, which qualifies every unexported name.
func (ft FieldType) stampedName() string {
	if ft.PkgPath == "" {
		return string(ft.Name)
	}
	return ft.PkgPath + "." + string(ft.Name)
}

// sortForPackage sorts the methods by their package-qualified identity name
// (idName with pkgPath as the fallback) — the SAME key typeIDForPackage emits
// with. Keying the sort and the emission identically means the order does not
// depend on whether a method's PkgPath is stamped (cross-package hoist) or
// empty (same-package fallback), so the same logical interface always yields
// one TypeID. Panics on a duplicate qualified name.
func (l FieldTypeList) sortForPackage(pkgPath string) {
	sort.SliceStable(l, func(i, j int) bool {
		return l[i].idName(pkgPath) < l[j].idName(pkgPath)
	})
	for i := 1; i < len(l); i++ {
		if l[i].idName(pkgPath) == l[i-1].idName(pkgPath) {
			panic(fmt.Sprintf("duplicate name found in field list: %s", l[i].idName(pkgPath)))
		}
	}
}

// User should call sort for interface methods.
// XXX how though?
func (l FieldTypeList) TypeID() TypeID {
	var w typeIDWriter
	for i, ft := range l {
		if i != 0 {
			w.write(";")
		}
		if ft.Name != "" {
			w.write(string(ft.Name), " ")
		}
		w.write(ft.Type.TypeID().String())
	}
	return w.typeID()
}

// For use in fields of packages, structs, and interfaces, where any
// unexported lowercase fields are private and unequal to other package
// types. stored skips the id cap, see typeIDWriter.
func (l FieldTypeList) typeIDForPackage(pkgPath string, stored bool) TypeID {
	w := typeIDWriter{stored: stored}
	for i, ft := range l {
		if i != 0 {
			w.write(";")
		}
		// idName qualifies an unexported method by its origin package
		// (ft.PkgPath when flattened out of another package, else pkgPath).
		w.write(ft.idName(pkgPath), " ", ft.Type.TypeID().String())
	}
	return w.typeID()
}

func (l FieldTypeList) HasUnexported() bool {
	for _, ft := range l {
		if debug {
			if ft.Name == "" {
				// incorrect usage.
				panic("should not happen")
			}
		}
		if !isUpper(string(ft.Name)) {
			return true
		}
	}
	return false
}

func (l FieldTypeList) String() string {
	return l.string(true, "; ")
}

// StringForFunc returns a list of the fields, suitable for functions.
// Compared to [FieldTypeList.String], this method does not return field names,
// and separates the fields using ", ".
func (l FieldTypeList) StringForFunc() string {
	return l.string(false, ", ")
}

func (l FieldTypeList) string(withName bool, sep string) string {
	return boundedText(maxTypeTextBytes, func(mw *meteredWriter) { writeFieldTypes(mw, l, withName, sep) })
}

// Like TypeID() but without considering field names;
// used for function parameters and results. stored skips the id cap, see
// typeIDWriter.
func (l FieldTypeList) unnamedTypeID(stored bool) TypeID {
	w := typeIDWriter{stored: stored}
	for i, ft := range l {
		if i != 0 {
			w.write(";")
		}
		w.write(ft.Type.TypeID().String())
	}
	return w.typeID()
}

func (l FieldTypeList) Types() []Type {
	res := make([]Type, len(l))
	for i, ft := range l {
		res[i] = ft.Type
	}
	return res
}

// ----------------------------------------
// Held realm types

// heldRealm is a realm-declared struct or array type held inline by another
// type; typ names it in allocator refusals.
type heldRealm struct {
	pid PkgID
	typ Type
}

// ----------------------------------------
// Array type

type ArrayType struct {
	Len int
	Elt Type
	Vrd bool

	typeid TypeID

	// heldRealms caches what Elt holds inline, one entry per realm, in walk
	// order (see heldRealmsOf). nil: not computed; non-nil, possibly empty:
	// final. Not serialized; types are immutable after preprocess.
	heldRealms heldRealmsCache
	funcHold   funcHoldCache // see holdsFuncByValue
	stored     bool          // read back from the store, see typeIDWriter.
}

func (at *ArrayType) Kind() Kind {
	return ArrayKind
}

func (at *ArrayType) TypeID() TypeID {
	if at.typeid.IsZero() {
		at.typeid = typeIDOf(at.stored, "[", strconv.Itoa(at.Len), "]", at.Elt.TypeID().String())
	}
	return at.typeid
}

func (at *ArrayType) String() string {
	return typeString(at)
}

func (at *ArrayType) Elem() Type {
	return at.Elt
}

func (at *ArrayType) GetPkgPath() string {
	return "" // XXX panic?
}

func (at *ArrayType) IsNamed() bool {
	return false
}

// ----------------------------------------
// Slice type

var gByteSliceType = &SliceType{
	Elt: Uint8Type,
	Vrd: false,
}

type SliceType struct {
	Elt Type
	Vrd bool // used for *FuncType.HasVarg()

	typeid TypeID
	stored bool // read back from the store, see typeIDWriter.
	Mut    bool `json:",omitempty"` // 0.10 `mut` mark; stored, not part of TypeID.
}

func (st *SliceType) IsMut() bool   { return st.Mut }
func (st *SliceType) SetMut(v bool) { st.Mut = v }

func (st *SliceType) Kind() Kind {
	return SliceKind
}

func (st *SliceType) TypeID() TypeID {
	if st.typeid.IsZero() {
		// same whether .Vrd or not.
		st.typeid = typeIDOf(st.stored, "[]", st.Elt.TypeID().String())
	}
	return st.typeid
}

func (st *SliceType) String() string {
	return typeString(st)
}

func (st *SliceType) Elem() Type {
	return st.Elt
}

func (st *SliceType) GetPkgPath() string {
	return "" // XXX panic?
}

func (st *SliceType) IsNamed() bool {
	return false
}

// ----------------------------------------
// Pointer type

type PointerType struct {
	Elt Type

	typeid TypeID
	stored bool // read back from the store, see typeIDWriter.
	Mut    bool `json:",omitempty"` // 0.10 `mut` mark; stored, not part of TypeID.
}

func (pt *PointerType) IsMut() bool   { return pt.Mut }
func (pt *PointerType) SetMut(v bool) { pt.Mut = v }

func (pt *PointerType) Kind() Kind {
	return PointerKind
}

func (pt *PointerType) TypeID() TypeID {
	if pt.typeid.IsZero() {
		pt.typeid = typeIDOf(pt.stored, "*", pt.Elt.TypeID().String())
	}
	return pt.typeid
}

func (pt *PointerType) String() string {
	if pt == nil {
		panic("invalid nil pointer type")
	} else if pt.Elt == nil {
		panic("invalid nil pointer element type")
	} else {
		return typeString(pt)
	}
}

func (pt *PointerType) Elem() Type {
	return pt.Elt
}

func (pt *PointerType) GetPkgPath() string {
	return pt.Elt.GetPkgPath()
}

func (pt *PointerType) IsNamed() bool {
	return false
}

// applyPointerDeref rewrites, in place, a trail that was found through a
// pointer's element type (pointers to declared types and structs expose
// embedded methods and fields; see tests/selector_test.go for examples).
func applyPointerDeref(trail []ValuePath) {
	switch trail[0].Type {
	case VPField:
		// Case 1: If trail is of form [VPField, VPField, ... VPPtrMethod],
		// that is, one or more fields followed by a pointer method,
		// convert to [VPSubrefField, VPSubrefField, ... VPDerefPtrMethod].
		fieldsThenPtrMethod := trail[len(trail)-1].Type == VPPtrMethod
		if fieldsThenPtrMethod {
			for _, path := range trail[:len(trail)-1] {
				if path.Type != VPField {
					fieldsThenPtrMethod = false
					break
				}
			}
		}
		if fieldsThenPtrMethod {
			for i := range trail {
				if i < len(trail)-1 {
					trail[i].Type = VPSubrefField
				} else {
					trail[i].Type = VPDerefPtrMethod
				}
			}
		} else {
			// Case 2: otherwise, is just a deref field.
			trail[0].Type = VPDerefField
			switch trail[0].Depth {
			case 0:
				// *PointerType > *StructType.Field has depth 0.
			case 1:
				// *DeclaredType > *StructType.Field has depth 1 (& type VPField).
				// *PointerType > *DeclaredType > *StructType.Field has depth 2.
				trail[0].SetDepth(2)
			default:
				panic("should not happen")
			}
		}
	case VPValMethod:
		trail[0].Type = VPDerefValMethod
	case VPPtrMethod:
		trail[0].Type = VPDerefPtrMethod
	case VPDerefValMethod, VPDerefPtrMethod:
		panic("should not happen")
	default:
		panic("should not happen")
	}
}

// ----------------------------------------
// Struct type

type StructType struct {
	PkgPath string
	Fields  []FieldType

	typeid TypeID
	stored bool // read back from the store, see typeIDWriter.

	// pkgID is the lazy-cached PkgID derived from PkgPath. Populated
	// on first GetPkgID() call. Used by the allocator's
	// construction-time check via getDeclaredPkgID. Not serialized
	// (unexported, re-derived deterministically from PkgPath).
	pkgID PkgID

	// effectiveFields caches the field-side accessible-name count:
	// direct fields + promoted fields through embedded structs (and
	// through DeclaredType.Base when the base is a struct). Sentinel
	// 0 means "not computed" (or "0 fields"); len(Fields)==0 short-
	// circuits before consulting the cache. Set only when the walk
	// fully resolves (no cycle break and no early-exit past cap).
	// Not serialized.
	effectiveFields uint16
	// effectiveMethods caches the method-side count promoted into this
	// struct via embedding: DeclaredType.Methods plus any embedded
	// interface's effective method count. Mirrors effectiveFields'
	// caching rules. Not serialized.
	effectiveMethods uint16

	// comparable caches isComparable(this) as a tristate: 0 = not yet
	// computed, 1 = comparable, 2 = uncomparable. Without it, comparing
	// an interface whose dynamic type fans out (struct{a, b T}) re-walks
	// the field graph exponentially on every comparison. Re-derived
	// deterministically from Fields; not serialized, mirroring
	// effectiveFields/effectiveMethods.
	comparable uint8

	// heldRealms caches the realm struct/array types this struct holds
	// inline, in walk order (see heldRealmsOf). nil: not computed; non-nil,
	// possibly empty: final. Not serialized; types are immutable post-preprocess.
	heldRealms heldRealmsCache
	funcHold   funcHoldCache // see holdsFuncByValue
}

func (st *StructType) Kind() Kind {
	return StructKind
}

func (st *StructType) TypeID() TypeID {
	if st.typeid.IsZero() {
		// NOTE Struct types expressed or declared in different packages
		// may have the same TypeID if and only if neither have
		// unexported fields.  st.PkgPath is only included in field
		// names that are not uppercase.
		st.typeid = typeIDOf(st.stored, "struct{", FieldTypeList(st.Fields).typeIDForPackage(st.PkgPath, st.stored).String(), "}")
	}
	return st.typeid
}

func (st *StructType) String() string {
	return typeString(st)
}

func (st *StructType) Elem() Type {
	panic("struct types have no (universal) elements")
}

func (st *StructType) GetPkgPath() string {
	return st.PkgPath
}

// hasInaccessibleUnexportedFields reports whether this struct, viewed from
// callerPkgPath, has unexported fields the caller cannot set via a positional
// (unkeyed) composite literal. The cheap PkgPath comparison short-circuits
// before iterating fields.
func (st *StructType) hasInaccessibleUnexportedFields(callerPkgPath string) bool {
	return st.PkgPath != callerPkgPath &&
		FieldTypeList(st.Fields).HasUnexported()
}

func (st *StructType) IsNamed() bool {
	return false
}

// NOTE only matches direct fields (an embedded field by its type name);
// promoted fields are resolved by findEmbeddedFieldType().
func (st *StructType) GetPathForName(n Name) ValuePath {
	for i := 0; i < len(st.Fields); i++ {
		ft := st.Fields[i]
		if ft.Name == n {
			if i > 2<<16-1 {
				panic("too many fields")
			}
			return NewValuePathField(0, uint16(i), n)
		}
	}
	panic(fmt.Sprintf("struct type %s has no field %s",
		st.String(), n))
}

func (st *StructType) GetStaticTypeOfAt(path ValuePath) Type {
	if debug {
		if path.Depth != 0 {
			panic("expected path.Depth of 0")
		}
	}
	return st.Fields[path.Index].Type
}

// ----------------------------------------
// Package type

// The package type holds no data.
// The PackageNode holds static declarations,
// and the PackageValue embeds a block.
var gPackageType = &PackageType{}

type PackageType struct {
	typeid TypeID
}

func (pt *PackageType) Kind() Kind {
	return PackageKind
}

func (pt *PackageType) TypeID() TypeID {
	if pt.typeid.IsZero() {
		pt.typeid = typeid("package{}")
	}
	return pt.typeid
}

func (pt *PackageType) String() string {
	return "package{}"
}

func (pt *PackageType) Elem() Type {
	panic("package types have no elements")
}

func (pt *PackageType) GetPkgPath() string {
	panic("package types has no package path (unlike package values)")
}

func (pt *PackageType) IsNamed() bool {
	panic("package types have no property called named")
}

// ----------------------------------------
// Interface type

type InterfaceType struct {
	PkgPath string
	Methods []FieldType
	Generic Name // for uverse "generics"

	typeid    TypeID
	stored    bool // read back from the store, see typeIDWriter.
	Mut       bool `json:",omitempty"` // 0.10 `mut` mark; stored, not part of TypeID.
	roFromMut bool // Interrealm v3 ROProject of a non-empty mut interface.

	// effectiveMethods caches the total method count counting through
	// embedded interfaces. Same sentinel/caching semantics as
	// StructType.effectiveFields. Not serialized.
	effectiveMethods uint16
}

func (it *InterfaceType) IsMut() bool   { return it.Mut }
func (it *InterfaceType) SetMut(v bool) { it.Mut = v }

// General empty interface.

func (it *InterfaceType) IsEmptyInterface() bool {
	return len(it.Methods) == 0
}

func (it *InterfaceType) Kind() Kind {
	return InterfaceKind
}

func (it *InterfaceType) TypeID() TypeID {
	if debug {
		if it.Generic != "" {
			panic("generic type has no TypeID")
		}
	}
	if it.typeid.IsZero() {
		// Identity is the flattened method set; an embed-carrying Methods
		// list would emit a nonsense TypeID. Interior invariant only: the
		// decode boundary (fillType) rejects such state ungated.
		if debugAssert {
			for i := range it.Methods {
				if it.Methods[i].Type.Kind() == InterfaceKind {
					it.panicUnflattened(it.Methods[i])
				}
			}
		}
		// NOTE Interface types expressed or declared in different
		// packages may have the same TypeID if and only if
		// neither have unexported fields.  pt.Path is only
		// included in field names that are not uppercase.
		ms := FieldTypeList(it.Methods)
		// XXX pre-sort.
		// Sort with the same package fallback emission uses, so stamped
		// (cross-package hoist) and unstamped (same-package fallback) entries
		// of the same interface always produce one TypeID.
		ms.sortForPackage(it.PkgPath)
		it.typeid = typeIDOf(it.stored, "interface{", ms.typeIDForPackage(it.PkgPath, it.stored).String(), "}")
	}
	return it.typeid
}

func (it *InterfaceType) GetMethodFieldType(mname Name) *FieldType {
	for i := range it.Methods {
		im := &it.Methods[i]
		if im.Name == mname {
			return im
		}
	}
	return nil
}

func (it *InterfaceType) String() string {
	return typeString(it)
}

func (it *InterfaceType) Elem() Type {
	panic("interface types have no elements")
}

func (it *InterfaceType) GetPkgPath() string {
	return it.PkgPath
}

func (it *InterfaceType) IsNamed() bool {
	return false
}

func (it *InterfaceType) FindEmbeddedFieldType(callerPath string, n Name) (
	trail []ValuePath, hasPtr bool, rcvr Type, ft Type, accessError bool,
) {
	// Methods is flattened at construction (flattenInterfaceMethods): every
	// entry is a concrete method (FuncType), so lookup is a flat scan.
	for _, im := range it.Methods {
		if debugAssert && im.Type.Kind() == InterfaceKind {
			it.panicUnflattened(im)
		}
		if im.Name == n {
			// Ensure exposed or package match. Gate against the method's
			// origin package (its stamp when flattened out of another
			// package), not the enclosing interface's — same rule as
			// checkImplementedBy below. A same-spelled unexported method
			// from another package is a distinct method: skip it and keep
			// scanning for one with a matching identity.
			if !isUpper(string(n)) && im.originPkg(it.PkgPath) != callerPath {
				accessError = true
				continue
			}
			// match found.
			tr := []ValuePath{NewValuePathInterface(n)}
			return tr, false, nil, im.Type, false
		}
	}
	return nil, false, nil, nil, accessError
}

// panicUnflattened reports an InterfaceKind entry in Methods — impossible
// from any construction path (all flatten via flattenInterfaceMethods), so it
// can only be state persisted by code that predates interface flattening,
// which is unsupported; see adr/pr5739_interface_method_set_flattening.md.
// Enforced ungated at the decode boundary (fillType); interior sites assert
// under -tags debugAssert.
func (it *InterfaceType) panicUnflattened(im FieldType) {
	panic(fmt.Sprintf(
		"unflattened embedded interface %q in %s",
		im.Name, it.String()))
}

// checkImplementedBy reports whether ot satisfies the interface (nil error) or
// why it does not, charging the embedding-graph BFS against gm and threading
// the meter down into findEmbeddedFieldType so the per-embedded-field work is
// billed. Both preprocess (gm = the preprocess meter) and runtime
// (gm = m.GasMeter) call it. gm may be nil only off consensus paths (tests,
// debug asserts); there is deliberately no nil-defaulting exported wrapper, so
// an unmetered call is visible at its call site.
// TODO: optimize somehow.
func (it *InterfaceType) checkImplementedBy(gm store.GasMeter, ot Type) error {
	// Charge gas for the per-method interface implementation verification.
	// Each method is looked up on a shared embedWalk
	// BFS over the struct's embedding graph. OpCPUSlopeTypeAssertIface (355 gas)
	// mirrors the runtime type-assertion charge in op_expressions.go.
	chargeCPUGas(gm, OpCPUSlopeTypeAssertIface*int64(len(it.Methods)))
	// One walk of ot's embedding graph serves every method lookup below: the
	// graph is expanded once (OpCPUSlopeEmbedExpand per type) and re-scanned
	// per name (OpCPUSlopeEmbedScan per entry, plus OpCPUSlopeEmbedTrailHop
	// per hop of a hit), instead of being rebuilt from the root for each of
	// the (up to MaxInterfaceMethods) methods.
	w := newEmbedWalk(gm, ot)
	for _, im := range it.Methods {
		if debugAssert && im.Type.Kind() == InterfaceKind {
			it.panicUnflattened(im)
		}
		// find method in field. Gate unexported-method access against the
		// method's origin package (its stamp when flattened out of another
		// package), not the enclosing interface's — otherwise a type could
		// satisfy another package's sealed interface.
		trail, hp, rt, ft, status := w.find(im.originPkg(it.PkgPath), im.Name)
		mname := im.stampedName()
		if status != embedLookupFound {
			return fmt.Errorf("missing method %s", mname)
		}
		// Seal enforcement: a dot-named marker method (e.g. `.seal` on the
		// uverse `realm` interface) is undeclarable in user source — the
		// parser rejects identifiers beginning with `.` — so the only types
		// that legitimately carry it are the runtime types that natively
		// declare it (`.grealm`). It must therefore be satisfied by a method
		// declared directly on the concrete type, never one PROMOTED through
		// an embedded field. Embedding a live `realm` value would otherwise
		// inherit `.seal` (satisfying the interface) while the embedder
		// overrides identity methods such as Address()/PkgPath() — splitting
		// liveness (from the embedded realm) from identity (from the
		// overrides) and defeating the seal's guarantee that both originate
		// from the same concrete `.grealm`. See gnovm/adr/acd01fa29_realm_seal_embedding.md.
		// A directly-declared method resolves as a lone method value-path; a
		// promoted one prepends at least one embedded-field hop, so its trail
		// is longer than a single element. Reject the latter for markers.
		if isSealedMarkerName(im.Name) && trailPromotedThroughField(trail) {
			return fmt.Errorf("missing method %s", mname)
		}
		if mt, ok := ft.(*FuncType); ok {
			// if method is pointer receiver, check addressability:
			if _, ptrRcvr := rt.(*PointerType); ptrRcvr && !hp {
				return fmt.Errorf("method %s has pointer receiver", mname) // not addressable.
			}
			// check for func type equality.
			dmtid := mt.TypeID()
			imtid := im.Type.TypeID()
			if dmtid != imtid {
				return fmt.Errorf("wrong type for method %s", mname)
			}
		} else {
			return fmt.Errorf("wrong type for method %s", mname)
		}
	}
	return nil
}

// isSealedMarkerName reports whether n is a runtime seal marker: a
// dot-prefixed method name. The Gno parser rejects identifiers beginning
// with `.`, so such names cannot originate from user source and only the
// runtime declares them (e.g. `.seal`). See checkImplementedBy.
func isSealedMarkerName(n Name) bool {
	return len(n) > 0 && n[0] == '.'
}

// trailPromotedThroughField reports whether the method-resolution trail
// reaches its target by descending through one or more embedded fields, i.e.
// the method is promoted rather than declared directly on the concrete type.
// A directly-declared method resolves as a lone method value-path (a trail of
// length one); a promoted one prepends at least one field hop, so any trail
// longer than a single element is a promotion. Using the length rather than
// matching the head's VPType also covers the VPSubrefField / deref-method head
// forms that applyPointerDeref produces for a pointer method reached through
// fields. See checkImplementedBy.
func trailPromotedThroughField(trail []ValuePath) bool {
	return len(trail) > 1
}

func (it *InterfaceType) GetPathForName(n Name) ValuePath {
	return NewValuePathInterface(n)
}

// ----------------------------------------
// Chan type

type ChanType struct {
	Dir ChanDir
	Elt Type

	typeid TypeID
}

func (ct *ChanType) Kind() Kind {
	return ChanKind
}

func (ct *ChanType) TypeID() TypeID {
	if ct.typeid.IsZero() {
		switch ct.Dir {
		case SEND | RECV:
			ct.typeid = newTypeID("chan{", ct.Elt.TypeID().String(), "}")
		case SEND:
			ct.typeid = newTypeID("<-chan{", ct.Elt.TypeID().String(), "}")
		case RECV:
			ct.typeid = newTypeID("chan<-{", ct.Elt.TypeID().String(), "}")
		default:
			panic("should not happen")
		}
	}
	return ct.typeid
}

func (ct *ChanType) String() string {
	return typeString(ct)
}

func (ct *ChanType) Elem() Type {
	return ct.Elt
}

func (ct *ChanType) GetPkgPath() string {
	return "" // XXX panic?
}

func (ct *ChanType) IsNamed() bool {
	return false
}

// ----------------------------------------
// Function type

type FuncType struct {
	Params  []FieldType
	Results []FieldType

	typeid TypeID
	stored bool // read back from the store, see typeIDWriter.
	bound  *FuncType
	Scoped bool `json:",omitempty"` // 0.10 `scoped` mark; stored, not part of TypeID.
	Mut    bool `json:",omitempty"` // 0.10 `mut` mark: a call changes the func's own state; stored as Scoped is.

	// roFromMut marks a read-only view of a mut func, which may not be called
	// (static checking only, see ROProject).
	roFromMut bool

	// specified marks the func type Specify builds for a uverse generic such
	// as append or copy. It repeats its operands' types, each already under
	// the id cap, a fixed number of times, so its own id skips the cap.
	specified bool
}

func (ft *FuncType) IsScoped() bool   { return ft.Scoped }
func (ft *FuncType) SetScoped(v bool) { ft.Scoped = v }
func (ft *FuncType) IsMut() bool      { return ft.Mut }
func (ft *FuncType) SetMut(v bool)    { ft.Mut = v }

// true for predefined func types that are not filled in yet.
func (ft *FuncType) IsZero() bool {
	// XXX be explicit.
	return ft.Params == nil && ft.Results == nil && ft.typeid.IsZero() && ft.bound == nil
}

// if ft is a method, returns whether method takes a pointer receiver.
func (ft *FuncType) HasPointerReceiver() bool {
	if debug {
		if len(ft.Params) == 0 {
			panic("expected unbound method function type, but found no receiver parameter.")
		}
	}
	_, ok := ft.Params[0].Type.(*PointerType)
	return ok
	// return ft.Params[0].Type.Kind() == PointerKind
}

func (ft *FuncType) Kind() Kind {
	return FuncKind
}

// bound function type w/o receiver (if ft is a method).
func (ft *FuncType) BoundType() *FuncType {
	if ft.bound == nil {
		// The bound type's id is a part of ft's, so it keeps ft's exemption
		// from the id cap.
		ft.bound = &FuncType{
			Params:    ft.Params[1:],
			Results:   ft.Results,
			stored:    ft.stored,
			specified: ft.specified,
		}
	}
	return ft.bound
}

// unbound function type
func (ft *FuncType) UnboundType(rft FieldType) *FuncType {
	return &FuncType{
		Params:  append([]FieldType{rft}, ft.Params...),
		Results: ft.Results,
	}
}

// given the call arg types (and whether is ...varg), specify any
// generic types to return the ultimate specified func type.
// Any untyped arg types are first converted to its default type.
// NOTE: if ft.HasVarg() and !isVarg, argTVs[len(ft.Params):]
// are ignored (since they are of the same type as
// argTVs[len(ft.Params)-1]).
func (ft *FuncType) Specify(store Store, n Node, argTVs []TypedValue, isVarg bool) *FuncType {
	hasGenericParams := false
	hasGenericResults := false
	for _, pf := range ft.Params {
		if isGeneric(pf.Type) {
			hasGenericParams = true
			break
		}
	}
	for _, rf := range ft.Results {
		if isGeneric(rf.Type) {
			hasGenericResults = true
			break
		}
	}
	if !hasGenericParams && hasGenericResults {
		panic("function with generic results require matching generic params")
	}
	if !hasGenericParams && !hasGenericResults {
		return ft // no changes.
	}
	lookup := map[Name]Type{}
	hasVarg := ft.HasVarg()
	paramsToSpecify := ft.Params
	if hasVarg && !isVarg {
		lastParam := ft.Params[len(ft.Params)-1]
		if isGeneric(lastParam.Type) {
			// consolidate vargs into slice.
			var nvarg int
			var vargt Type
			for i := len(ft.Params) - 1; i < len(argTVs); i++ {
				nvarg++
				varg := argTVs[i]
				if varg.T == nil {
					continue
				} else if vargt == nil {
					vargt = varg.T
				} else if isUntyped(varg.T) && vargt.TypeID() == defaultTypeOf(varg.T).TypeID() {
					vargt = defaultTypeOf(varg.T)
				} else if vargt.TypeID() != varg.T.TypeID() {
					panic(fmt.Sprintf(
						"incompatible varg types: expected %v, got %s",
						vargt.String(),
						varg.T.String()))
				}
			}
			if nvarg == 0 {
				// If we have no args, consider it as an untyped nil.
				argTVs = append(argTVs[:len(ft.Params)-1], TypedValue{
					T: nil,
					V: nil,
				})
				// Do not process the type of the last argument.
				paramsToSpecify = paramsToSpecify[:len(paramsToSpecify)-1]
			} else {
				if vargt == nil {
					panic(fmt.Sprintf(
						"unspecified generic varg %s",
						lastParam.String()))
				}
				argTVs = argTVs[:len(ft.Params)-1]
				argTVs = append(argTVs, TypedValue{
					T: &SliceType{Elt: vargt, Vrd: true},
					V: nil,
				})
			}
		} else {
			// just use already specific type.
			argTVs = argTVs[:len(ft.Params)-1]
			argTVs = append(argTVs, TypedValue{
				T: lastParam.Type,
				V: nil,
			})
		}
	}
	// specify generic types from args.
	for i, pf := range paramsToSpecify {
		arg := &argTVs[i]
		if arg.T.Kind() == TypeKind {
			specifyType(store, n, lookup, pf.Type, arg.T, arg.GetType())
		} else {
			specifyType(store, n, lookup, pf.Type, arg.T, nil)
		}
	}
	// apply specifics to generic params and results.
	pfts := make([]FieldType, len(ft.Params))
	rfts := make([]FieldType, len(ft.Results))
	for i, pft := range ft.Params {
		// default case.
		pt, _ := applySpecifics(lookup, pft.Type)
		pfts[i] = FieldType{
			Name: pft.Name,
			Type: pt,
		}
	}
	for i, rft := range ft.Results {
		rt, _ := applySpecifics(lookup, rft.Type)
		rfts[i] = FieldType{
			Name: rft.Name,
			Type: rt,
		}
	}
	return &FuncType{
		Params:    pfts,
		Results:   rfts,
		specified: true,
	}
}

func (ft *FuncType) TypeID() TypeID {
	// Two functions of different realms can have the same
	// type, because the method signature doesn't change, and
	// this exchangeability is useful to denote type semantics.
	ps := FieldTypeList(ft.Params)
	rs := FieldTypeList(ft.Results)
	if ft.typeid.IsZero() {
		uncapped := ft.stored || ft.specified
		ft.typeid = typeIDOf(uncapped, "func(", ps.unnamedTypeID(uncapped).String(), ")(", rs.unnamedTypeID(uncapped).String(), ")")
	}
	return ft.typeid
}

func (ft *FuncType) String() string {
	return typeString(ft)
}

func (ft *FuncType) Elem() Type {
	panic("function types have no elements")
}

func (ft *FuncType) GetPkgPath() string {
	panic("function types have no package path")
}

func (ft *FuncType) IsNamed() bool {
	return false
}

func (ft *FuncType) HasVarg() bool {
	if numParams := len(ft.Params); numParams == 0 {
		return false
	} else {
		lpt := ft.Params[numParams-1].Type
		if lat, ok := lpt.(*SliceType); ok {
			return lat.Vrd
		} else {
			return false
		}
	}
}

func (ft *FuncType) IsCrossing() bool {
	if numParams := len(ft.Params); numParams == 0 {
		return false
	} else {
		fpt := ft.Params[0].Type
		return fpt == gRealmType
	}
}

// ----------------------------------------
// Map type

type MapType struct {
	Key   Type
	Value Type

	typeid TypeID
	stored bool // read back from the store, see typeIDWriter.
	Mut    bool `json:",omitempty"` // 0.10 `mut` mark; stored, not part of TypeID.
}

func (mt *MapType) IsMut() bool   { return mt.Mut }
func (mt *MapType) SetMut(v bool) { mt.Mut = v }

func (mt *MapType) Kind() Kind {
	return MapKind
}

func (mt *MapType) TypeID() TypeID {
	if mt.typeid.IsZero() {
		mt.typeid = typeIDOf(mt.stored, "map[", mt.Key.TypeID().String(), "]", mt.Value.TypeID().String())
	}
	return mt.typeid
}

func (mt *MapType) String() string {
	return typeString(mt)
}

func (mt *MapType) Elem() Type {
	return mt.Value
}

func (mt *MapType) GetPkgPath() string {
	return "" // XXX panic?
}

func (mt *MapType) IsNamed() bool {
	return false
}

// ----------------------------------------
// Type (typeval) type

type TypeType struct { // nothing yet.
}

var gTypeType = &TypeType{}

func (tt *TypeType) Kind() Kind {
	return TypeKind
}

func (tt *TypeType) TypeID() TypeID {
	return typeid("type{}")
}

func (tt *TypeType) String() string {
	return string("type{}")
}

func (tt *TypeType) Elem() Type {
	panic("typeval types have no elements")
}

func (tt *TypeType) GetPkgPath() string {
	panic("typeval types have no package path")
}

func (tt *TypeType) IsNamed() bool {
	panic("typeval types have no property called 'named'")
}

// ----------------------------------------
// Declared type
// Declared types have a name, base (underlying) type,
// and associated methods.

type DeclaredType struct {
	PkgPath   string
	Name      Name         // name of declaration
	ParentLoc Location     // for disambiguation
	Base      Type         // not a DeclaredType
	Methods   []TypedValue // {T:*FuncType,V:*FuncValue}...

	typeid TypeID
	sealed bool // for ensuring correctness with recursive types.

	// pkgID is the lazy-cached PkgID derived from PkgPath. Populated
	// on first GetPkgID() call. Used by the allocator's
	// construction-time check via getDeclaredPkgID. Not serialized.
	pkgID PkgID

	// methodIndex maps method Name → its position in Methods for O(1)
	// lookup once len(Methods) exceeds methodIndexThreshold. Holds both
	// value- and pointer-receiver methods (they share the Methods slice).
	// Built lazily; maintained by TryDefineMethod on append. Not serialized.
	//
	// CONTRACT: any code mutating Methods directly (instead of via
	// TryDefineMethod) must nil out methodIndex, or the index goes stale.
	// Known direct writers, all currently safe:
	//   - amino UnmarshalBinary2 zeros the whole struct then re-populates
	//     Methods; methodIndex is correctly nil and lazily rebuilt on
	//     first lookupMethod.
	//   - realm.fillType rewrites Methods[i].T/V in place but never
	//     changes Name or len(Methods); invariant preserved.
	//   - test fixtures construct DeclaredType directly with empty or
	//     single-method slices; threshold is never crossed.
	// There is currently no method-removal API; if one is added, it must
	// either nil methodIndex or rewrite it.
	//
	// Single-threaded-preprocess invariant: lazy build via lookupMethod
	// mutates *dt; not safe for concurrent first-lookup access.
	methodIndex map[Name]uint16

	// heldRealms caches the realm struct/array types this declared type
	// holds inline, own realm first (see heldRealmsOf). nil: not computed;
	// non-nil, possibly empty: final. Not serialized; types are immutable
	// after preprocess.
	heldRealms heldRealmsCache
	funcHold   funcHoldCache // see holdsFuncByValue

	// Interrealm v3 mut form of a named type; saved as RefType.Mut.
	// orig points to the canonical *DeclaredType when this instance is a
	// `mut` or `ROProject` clone, so method tables always resolve against
	// the canonical declaration.
	isMut bool
	orig  *DeclaredType
	// declaring is set on the placeholder of a type whose declaration is
	// still being filled in; mutClones are the mut clones taken meanwhile,
	// refreshed once it is complete (see refreshMutClones).
	declaring bool
	mutClones []*DeclaredType
}

func (dt *DeclaredType) IsMut() bool { return dt.isMut }

// Canonical returns the canonical *DeclaredType for method lookup and definition.
func (dt *DeclaredType) Canonical() *DeclaredType {
	if dt.orig != nil {
		return dt.orig
	}
	return dt
}

// methodIndexThreshold gates the map build: most user types have ≤ a
// handful of methods, so linear scan wins below this. Above it, the map's
// O(1) lookup dominates the K-method × K-assignment workload that drives
// DEGEN11 WideIfaceConvK.
const methodIndexThreshold = 8

// Returns an unsealed *DeclaredType.
// Do not use for aliases.
func declareWith(pkgPath string, parent BlockNode, name Name, b Type) *DeclaredType {
	ploc := Location{}
	switch parent.(type) {
	case *PackageNode, *FileNode:
		// keep blank: package-level types get the canonical
		// pkgPath.name TypeID.
	case *FuncDecl, *FuncLitExpr:
		ploc = parent.GetLocation()
	default:
		// A type in a nested block is keyed to the block's own
		// location, which keeps same-named types in sibling blocks
		// of one function distinct. Only a block parsed from a file
		// has a location of its own: a block the preprocessor built
		// has a span derived from its parent's (Num > 0), and a block
		// evaluated outside a file has none. Those stay refused.
		ploc = parent.GetLocation()
		if ploc.IsZero() || ploc.Num != 0 {
			panic(fmt.Sprintf("expected type expr but got %T", parent))
		}
	}
	dt := &DeclaredType{
		PkgPath:   pkgPath,
		Name:      name,
		ParentLoc: ploc,
		Base:      baseOf(b),
		sealed:    false,
	}
	return dt
}

func BaseOf(t Type) Type {
	return baseOf(t)
}

func baseOf(t Type) Type {
	if dt, ok := t.(*DeclaredType); ok {
		return dt.Base
	} else {
		return t
	}
}

func unwrapPointerType(t Type) Type {
	if pt, ok := t.(*PointerType); ok {
		return pt.Elem()
	}
	return t
}

// arrayOrPtrToArray returns the array type t is, or points to.
func arrayOrPtrToArray(t Type) (*ArrayType, bool) {
	at, ok := baseOf(unwrapPointerType(baseOf(t))).(*ArrayType)
	return at, ok
}

// NOTE: it may be faster to switch on baseOf().
func (dt *DeclaredType) Kind() Kind {
	return dt.Base.Kind()
}

func (dt *DeclaredType) Seal() {
	dt.checkSeal()
	validateEmbedDepth(dt, string(dt.Name))
	dt.sealed = true
}

// MaxEmbedDepth bounds embed-chain depth for declared types, struct fields,
// and embedded interfaces. The check fires at type construction (Seal for
// named types; doOp{Struct,Interface}Type and staticTypeFromAST for inline
// types). Caps the worst-case FindEmbeddedFieldType trail length so that K
// repeated selector lookups stay O(K * MaxEmbedDepth) instead of O(K * N)
// for deeply nested source-level embed chains. 8 is well above any observed
// legitimate Gno code (deepest in stdlib + examples + tests is 3); the cap
// can be raised in a future release without invalidating existing programs.
const MaxEmbedDepth = 8

// MaxTypeDepth bounds composite type-expression nesting depth. Each
// composite-type wrapper (Pointer, Slice, Array, Chan, Map, Func, Struct,
// Interface) counts 1; DeclaredType is a LEAF for depth purposes (not
// transparent) — referencing a named type by name doesn't expose the
// named type's internal structure to the depth walker, mirroring how
// source-level type-expression nesting is read. Catches DeepSliceType,
// DeepArrayType, DeepFuncType, DeepAnonStruct, DeepPointerChain (all
// expressed as raw type-wrapper chains in source). Forward-compatible:
// the cap can be raised later without invalidating existing programs.
const MaxTypeDepth = 8

// typeDepth returns the maximum nesting depth of composite type wrappers
// reachable from t. visited prevents infinite recursion on self-pointer
// cycles like 'type Node struct{ *Node }'. Early-exits past MaxTypeDepth
// so per-call cost is bounded at O(MaxTypeDepth).
func typeDepth(t Type, visited map[Type]struct{}) int {
	if visited == nil {
		visited = map[Type]struct{}{}
	}
	if _, ok := visited[t]; ok {
		return 0
	}
	visited[t] = struct{}{}
	switch ct := t.(type) {
	case *PointerType:
		return 1 + typeDepth(ct.Elt, visited)
	case *SliceType:
		return 1 + typeDepth(ct.Elt, visited)
	case *ArrayType:
		return 1 + typeDepth(ct.Elt, visited)
	case *ChanType:
		return 1 + typeDepth(ct.Elt, visited)
	case *MapType:
		k := typeDepth(ct.Key, visited)
		v := typeDepth(ct.Value, visited)
		if k > v {
			return 1 + k
		}
		return 1 + v
	case *FuncType:
		maxDepth := 0
		for i := range ct.Params {
			if d := typeDepth(ct.Params[i].Type, visited); d > maxDepth {
				maxDepth = d
				if maxDepth > MaxTypeDepth {
					return 1 + maxDepth
				}
			}
		}
		for i := range ct.Results {
			if d := typeDepth(ct.Results[i].Type, visited); d > maxDepth {
				maxDepth = d
				if maxDepth > MaxTypeDepth {
					return 1 + maxDepth
				}
			}
		}
		return 1 + maxDepth
	case *StructType:
		maxDepth := 0
		for i := range ct.Fields {
			if d := typeDepth(ct.Fields[i].Type, visited); d > maxDepth {
				maxDepth = d
				if maxDepth > MaxTypeDepth {
					return 1 + maxDepth
				}
			}
		}
		return 1 + maxDepth
	case *InterfaceType:
		maxDepth := 0
		for i := range ct.Methods {
			if d := typeDepth(ct.Methods[i].Type, visited); d > maxDepth {
				maxDepth = d
				if maxDepth > MaxTypeDepth {
					return 1 + maxDepth
				}
			}
		}
		return 1 + maxDepth
	case *DeclaredType:
		// Leaf for depth purposes: a name reference to a named type
		// doesn't expose the named type's internal nesting to the
		// expression-level depth walker. Stops the walker from being
		// inflated by stdlib interfaces (e.g. io.Writer, error) used in
		// otherwise-shallow source.
		return 0
	default:
		return 0
	}
}

// validateTypeDepth panics if t's nesting depth exceeds MaxTypeDepth.
// Called at type-construction points in preprocess.go (evalStaticType,
// evalStaticTypeMachine, evalStaticTypeOfRawMachine) before the result
// is cached. Per-call O(MaxTypeDepth) thanks to typeDepth's early-exit.
//
// The display name is taken from x lazily — only on panic — because
// x.String() walks the entire AST subtree (O(expr-size)) and this
// function is on the hot path of every static-type evaluation; eager
// stringification produced an O(K^3) regression on cascading var-dep
// shapes (K^2 calls × O(K) stringify each).
func validateTypeDepth(t Type, x Expr) {
	if d := typeDepth(t, nil); d > MaxTypeDepth {
		var name string
		if x != nil {
			name = x.String()
		}
		panic(fmt.Sprintf(
			"type %s nesting depth %d exceeds max %d",
			name, d, MaxTypeDepth))
	}
}

// MaxInterfaceMethods bounds the effective method count of an
// InterfaceType (counting methods reached through any depth of
// interface embedding). Caps the per-checkImplementedBy iteration;
// combined with the methodIndex O(1) per-method lookup on concrete
// types, K assignments × MaxInterfaceMethods = bytes-linear preprocess
// work for interface-conversion patterns (DEGEN11 WideIfaceConvK).
const MaxInterfaceMethods = 128

// MaxStructFields bounds the field-side effective accessible-name count
// of a StructType: direct fields + promoted struct fields (recursing
// through DeclaredType.Base when the base is a struct, and through
// PointerType). Methods promoted via embedded named types or embedded
// interfaces are bounded separately by MaxInterfaceMethods. Caps
// per-FindEmbeddedFieldType walk size for wide-embedding patterns
// (DEGEN9 WideEmbed).
const MaxStructFields = 128

// embeddedInterface returns the underlying InterfaceType if t represents
// an embedded interface (raw *InterfaceType or *DeclaredType wrapping
// one); nil otherwise. Mirrors isInterfaceMethodEmbed but returns the
// underlying type for cache lookup rather than just a bool.
func embeddedInterface(t Type) *InterfaceType {
	switch ct := t.(type) {
	case *InterfaceType:
		return ct
	case *DeclaredType:
		if it, ok := ct.Base.(*InterfaceType); ok {
			return it
		}
	}
	return nil
}

// structSurface holds the two cap-relevant counts contributed by an
// embedded field's type: field-side names and promoted methods.
type structSurface struct {
	fields  int
	methods int
}

// reachableSurface returns the (fields, methods) contribution of t when
// it appears as an embedded field's type. Counts through DeclaredType
// (its Methods → methods bucket; its Base → followed), PointerType
// (passthrough), structs (effective fields go to fields bucket,
// effective promoted methods to methods bucket), and interfaces
// (effective methods go to methods bucket). fullyResolved is false if
// this walk or any sub-walk hit a cycle break.
func reachableSurface(t Type, visited map[Type]struct{}) (structSurface, bool) {
	methods := 0
	// Brent's cycle detection: meeting mark again means a named type points
	// back to itself, as `type A *A` does.
	mark, power, steps := t, 1, 0
	for {
		switch ct := t.(type) {
		case *DeclaredType:
			methods += len(ct.Canonical().Methods)
			t = ct.Base
		case *PointerType:
			t = ct.Elt
		case *StructType:
			sub, ok := effectiveStructSurface(ct, visited)
			sub.methods += methods
			return sub, ok
		case *InterfaceType:
			n, ok := effectiveInterfaceMethods(ct, visited)
			return structSurface{methods: methods + n}, ok
		default:
			return structSurface{methods: methods}, true
		}
		if t == mark {
			return structSurface{methods: methods}, false
		}
		if steps++; steps == power {
			mark, power, steps = t, power*2, 0
		}
	}
}

// effectiveInterfaceMethods returns (count, fullyResolved) for it.
// Memoized via it.effectiveMethods. Cycle-safe via visited map.
// Cache write is gated on fullyResolved && n ≤ MaxInterfaceMethods.
func effectiveInterfaceMethods(it *InterfaceType, visited map[Type]struct{}) (int, bool) {
	if it.effectiveMethods > 0 {
		return int(it.effectiveMethods), true
	}
	if len(it.Methods) == 0 {
		return 0, true
	}
	if visited == nil {
		visited = map[Type]struct{}{}
	}
	if _, ok := visited[it]; ok {
		return 0, false // cycle break — value depends on caller's visited
	}
	visited[it] = struct{}{}

	n := 0
	fully := true
	for i := range it.Methods {
		if eit := embeddedInterface(it.Methods[i].Type); eit != nil {
			sub, ok := effectiveInterfaceMethods(eit, visited)
			n += sub
			if !ok {
				fully = false
			}
		} else {
			n++ // regular method
		}
		if n > MaxInterfaceMethods {
			return n, fully
		}
	}
	if fully {
		it.effectiveMethods = uint16(n)
	}
	return n, fully
}

// effectiveStructSurface returns (fields, methods, fullyResolved) for st.
// Each direct field contributes 1 to the fields bucket. Embedded fields
// additionally contribute reachableSurface of the field type: promoted
// struct fields go to fields, embedded interface methods and embedded
// DeclaredType.Methods go to methods. Same caching rules as
// effectiveInterfaceMethods: cache only when fully && both ≤ cap.
func effectiveStructSurface(st *StructType, visited map[Type]struct{}) (structSurface, bool) {
	// effectiveMethods > 0 implies effectiveFields > 0 (methods only enter
	// via embedding, and each embed contributes 1 to fields); the disjunct
	// is defense-in-depth in case s.fields++ is ever pruned for embeds.
	if st.effectiveFields > 0 || st.effectiveMethods > 0 {
		return structSurface{
			fields:  int(st.effectiveFields),
			methods: int(st.effectiveMethods),
		}, true
	}
	if len(st.Fields) == 0 {
		return structSurface{}, true
	}
	if visited == nil {
		visited = map[Type]struct{}{}
	}
	if _, ok := visited[st]; ok {
		return structSurface{}, false
	}
	visited[st] = struct{}{}

	var s structSurface
	fully := true
	for i := range st.Fields {
		f := &st.Fields[i]
		s.fields++ // the field name itself is accessible
		if f.Embedded {
			sub, ok := reachableSurface(f.Type, visited)
			s.fields += sub.fields
			s.methods += sub.methods
			if !ok {
				fully = false
			}
		}
		if s.fields > MaxStructFields || s.methods > MaxInterfaceMethods {
			return s, fully
		}
	}
	if fully {
		st.effectiveFields = uint16(s.fields)
		st.effectiveMethods = uint16(s.methods)
	}
	return s, fully
}

// validateInterfaceMethods panics if it has more than
// MaxInterfaceMethods effective methods. Called at construction.
func validateInterfaceMethods(it *InterfaceType, displayName string) {
	if n, _ := effectiveInterfaceMethods(it, nil); n > MaxInterfaceMethods {
		panic(fmt.Sprintf(
			"interface %s has %d effective methods, exceeds max %d",
			displayName, n, MaxInterfaceMethods))
	}
}

// validateStructFields panics if st has more than MaxStructFields
// effective field-side names or more than MaxInterfaceMethods promoted
// methods. Called at construction.
func validateStructFields(st *StructType, displayName string) {
	s, _ := effectiveStructSurface(st, nil)
	if s.fields > MaxStructFields {
		panic(fmt.Sprintf(
			"struct %s has %d effective fields, exceeds max %d",
			displayName, s.fields, MaxStructFields))
	}
	if s.methods > MaxInterfaceMethods {
		panic(fmt.Sprintf(
			"struct %s has %d promoted methods, exceeds max %d",
			displayName, s.methods, MaxInterfaceMethods))
	}
}

// embedDepth returns the maximum depth of embedded-field / embedded-
// interface chains reachable from t. visited keys on the Type interface
// (pointer identity for composite types) and prevents infinite recursion
// on self-pointer cycles like `type Node struct{ *Node }`. Early-exits
// once accumulated depth exceeds MaxEmbedDepth so the per-call cost is
// bounded at O(MaxEmbedDepth).
//
// Counted contributions:
//   - StructType.Fields[i] with Embedded=true: 1 + depth(field-type)
//   - InterfaceType.Methods[i] whose Type is itself an interface: 1 + depth
//   - DeclaredType, PointerType: transparent passthrough (0 own contribution)
//
// Non-composite or non-embedding types return 0.
func embedDepth(t Type, visited map[Type]struct{}) int {
	if visited == nil {
		visited = map[Type]struct{}{}
	}
	if _, ok := visited[t]; ok {
		return 0
	}
	visited[t] = struct{}{}
	switch ct := t.(type) {
	case *DeclaredType:
		return embedDepth(ct.Base, visited)
	case *PointerType:
		return embedDepth(ct.Elt, visited)
	case *StructType:
		maxDepth := 0
		for i := range ct.Fields {
			f := &ct.Fields[i]
			if !f.Embedded {
				continue
			}
			if d := 1 + embedDepth(f.Type, visited); d > maxDepth {
				maxDepth = d
				if maxDepth > MaxEmbedDepth {
					return maxDepth
				}
			}
		}
		return maxDepth
	case *InterfaceType:
		maxDepth := 0
		for i := range ct.Methods {
			mt := ct.Methods[i].Type
			if !isInterfaceMethodEmbed(mt) {
				continue
			}
			if d := 1 + embedDepth(mt, visited); d > maxDepth {
				maxDepth = d
				if maxDepth > MaxEmbedDepth {
					return maxDepth
				}
			}
		}
		return maxDepth
	default:
		return 0
	}
}

// isInterfaceMethodEmbed reports whether an InterfaceType.Methods entry's
// Type represents an embedded interface (vs. a regular method whose
// signature is a *FuncType). declareWith collapses Base via baseOf, so
// Base of a *DeclaredType is never another *DeclaredType.
func isInterfaceMethodEmbed(t Type) bool {
	switch ct := t.(type) {
	case *InterfaceType:
		return true
	case *DeclaredType:
		_, ok := ct.Base.(*InterfaceType)
		return ok
	}
	return false
}

// validateEmbedDepth panics if t's embed depth exceeds MaxEmbedDepth.
// Called at type-finalization points (Seal for named types; immediately
// after construction for inline struct/interface types). Per-call cost is
// O(MaxEmbedDepth) thanks to embedDepth's early-exit.
func validateEmbedDepth(t Type, displayName string) {
	if d := embedDepth(t, nil); d > MaxEmbedDepth {
		panic(fmt.Sprintf(
			"type %s embed depth %d exceeds max %d",
			displayName, d, MaxEmbedDepth))
	}
}

// NOTE: dt.sealed is only for recursive types support:
// it is unsealed until the recursion definition is complete.
// it is not used to prevent the updating of declared types,
// such as adding new method functions.
func (dt *DeclaredType) checkSeal() {
	if dt.sealed {
		panic(fmt.Sprintf(
			"*DeclaredType %s already sealed",
			dt.Name))
	}
}

func (dt *DeclaredType) TypeID() TypeID {
	if dt.typeid.IsZero() {
		dt.typeid = DeclaredTypeID(dt.PkgPath, dt.ParentLoc, dt.Name)
	} else {
		// XXX delete this if tests pass.
		if dt.typeid != DeclaredTypeID(dt.PkgPath, dt.ParentLoc, dt.Name) {
			panic("should not happen")
		}
	}
	return dt.typeid
}

func DeclaredTypeID(pkgPath string, loc Location, name Name) TypeID {
	if loc.IsZero() { // package/file decl
		return typeidf("%s.%s", pkgPath, name)
	} else {
		return typeidf("%s[%s].%s", pkgPath, loc.String(), name)
	}
}

func (dt *DeclaredType) String() string {
	return typeString(dt)
}

func (dt *DeclaredType) Elem() Type {
	return dt.Base.Elem()
}

func (dt *DeclaredType) GetPkgPath() string {
	return dt.PkgPath
}

func (dt *DeclaredType) IsNamed() bool {
	return true
}

func (dt *DeclaredType) DefineMethod(fv *FuncValue) {
	if !dt.TryDefineMethod(fv) {
		panic(fmt.Sprintf("redeclaration of method %s.%s",
			dt.Name, fv.Name))
	}
}

// lookupMethod returns the index of method n in dt.Methods, or (0, false)
// if absent. Uses methodIndex for O(1) lookup once len(Methods) exceeds
// methodIndexThreshold; builds the index lazily on first call past
// threshold (e.g. after amino deserialization).
func (dt *DeclaredType) lookupMethod(n Name) (uint16, bool) {
	dt = dt.Canonical()
	if dt.methodIndex == nil && len(dt.Methods) > methodIndexThreshold {
		dt.buildMethodIndex()
	}
	if dt.methodIndex != nil {
		i, ok := dt.methodIndex[n]
		return i, ok
	}
	for i, tv := range dt.Methods {
		if tv.V.(*FuncValue).Name == n {
			return uint16(i), true
		}
	}
	return 0, false
}

// buildMethodIndex populates methodIndex from Methods. Uses first-wins on
// duplicates to match the linear-scan path's first-match contract;
// TryDefineMethod prevents duplicate appends, but the guard preserves
// invariants on directly-constructed test fixtures.
func (dt *DeclaredType) buildMethodIndex() {
	dt.methodIndex = make(map[Name]uint16, len(dt.Methods))
	for i, tv := range dt.Methods {
		name := tv.V.(*FuncValue).Name
		if _, ok := dt.methodIndex[name]; !ok {
			dt.methodIndex[name] = uint16(i)
		}
	}
}

// TryDefineMethod attempts to define the method fv on type dt.
// It returns false if this does not succeeds, as a result of a re-declaration.
func (dt *DeclaredType) TryDefineMethod(fv *FuncValue) bool {
	dt = dt.Canonical()
	name := fv.Name

	// Handle redeclarations via O(1) name lookup.
	if i, exists := dt.lookupMethod(name); exists {
		ofv := dt.Methods[i].V.(*FuncValue)

		// Do not allow redeclaring (override) a method.
		// In the future we may allow this, just like we
		// allow package-level function overrides.

		// Special case: if the type and location are the same,
		// ignore and do not redefine.
		// This is due to PreprocessAllFilesAndSaveBlocknodes,
		// and because the preprocessor fills some of the
		// method's FuncValue. Since the method was already
		// filled in prior to PreprocessAllFilesAndSaveBlocks,
		// there is no need to re-set it.
		// Keep this or move this check outside.
		if fv.Type.TypeID() == ofv.Type.TypeID() &&
			fv.Source.GetLocation() == ofv.Source.GetLocation() {
			return true
		}

		// Special case: allow defining a native body.
		// Name and index unchanged → methodIndex stays valid.
		if fv.Type.TypeID() == ofv.Type.TypeID() &&
			!ofv.IsNative() && fv.IsNative() {
			dt.Methods[i] = TypedValue{
				T: fv.Type, // keep old type.
				V: fv,
			}
			return true
		}

		// Otherwise fail and return false.
		return false
	}

	// If not redeclaring, just append.
	dt.Methods = append(dt.Methods, TypedValue{
		T: fv.Type,
		V: fv,
	})
	// Maintain methodIndex consistent with Methods: build at threshold-cross,
	// otherwise insert incrementally if the map already exists.
	if dt.methodIndex == nil && len(dt.Methods) > methodIndexThreshold {
		dt.buildMethodIndex()
	} else if dt.methodIndex != nil {
		dt.methodIndex[name] = uint16(len(dt.Methods) - 1)
	}
	return true
}

func (dt *DeclaredType) GetPathForName(n Name) ValuePath {
	// May be a method.
	if i, ok := dt.lookupMethod(n); ok {
		fv := dt.Canonical().Methods[i].V.(*FuncValue)
		// NOTE: makes code simple but requires preprocessor's
		// Store to pre-load method types.
		if fv.GetType(nil).HasPointerReceiver() {
			return NewValuePathPtrMethod(i, n)
		}
		return NewValuePathValMethod(i, n)
	}
	// Otherwise it is underlying.
	path := dt.Base.(ValuePather).GetPathForName(n)
	path.SetDepth(path.Depth + 1)
	return path
}

func (dt *DeclaredType) GetUnboundPathForName(n Name) ValuePath {
	if i, ok := dt.lookupMethod(n); ok {
		return NewValuePathField(0, i, n)
	}
	panic(fmt.Sprintf(
		"unknown *DeclaredType method named %s",
		n))
}

// The Preprocesses uses findEmbeddedFieldType() to set the path.
// OpSelector uses *TV.GetPointerTo(path), and for declared types, in turn
// uses *DT.GetValueAt(path) to find any methods (see values.go).
// i.e.,
//
//	preprocessor: findEmbeddedFieldType(callerPath, dt, name)
//	              *DT.GetValueAt(path) // from op_type/evalTypeOf()
//
//	     runtime: *TV.GetPointerTo(path)
//	               -> *DT.GetValueAt(path)
//
// NOTE: You cannot use the result to modify the method value as they will be
// copied.
func (dt *DeclaredType) GetValueAt(alloc *Allocator, store Store, path ValuePath) TypedValue {
	dt = dt.Canonical()
	switch path.Type {
	case VPInterface:
		panic("should not happen")
		// should call findEmbeddedFieldType(callerPath, dt, n) instead.
	case VPValMethod, VPPtrMethod, VPField:
		if path.Depth == 0 {
			mtv := dt.Methods[path.Index]
			// Fill in *FV.Parent.
			ft := mtv.T
			fv := mtv.V.(*FuncValue).Copy(alloc)
			fv.Parent = fv.GetParent(store)
			return TypedValue{T: ft, V: fv}
		} else {
			panic("DeclaredType.GetValueAt() expects depth == 0")
		}
	default:
		panic(fmt.Sprintf(
			"unexpected value path type %s",
			path.String()))
	}
}

// Like GetValueAt, but doesn't fill *FuncValue parent blocks.
func (dt *DeclaredType) GetStaticValueAt(path ValuePath) TypedValue {
	dt = dt.Canonical()
	switch path.Type {
	case VPInterface:
		panic("should not happen")
		// should call findEmbeddedFieldType(callerPath, dt, n) instead.
	case VPValMethod, VPPtrMethod, VPField:
		if path.Depth == 0 {
			return dt.Methods[path.Index]
		} else {
			panic("DeclaredType.GetStaticValueAt() expects depth == 0")
		}
	default:
		panic(fmt.Sprintf(
			"unexpected value path type %s",
			path.String()))
	}
}

// ----------------------------------------
// blockType

type blockType struct{} // no data

func (bt blockType) Kind() Kind {
	return BlockKind
}

func (bt blockType) TypeID() TypeID {
	return typeid("block")
}

func (bt blockType) String() string {
	return "block"
}

func (bt blockType) Elem() Type {
	panic("blockType has no elem type")
}

func (bt blockType) GetPkgPath() string {
	panic("blockType has no package path")
}

func (bt blockType) IsNamed() bool {
	panic("blockType has no property called named")
}

// ----------------------------------------
// heapItemType

type heapItemType struct{} // no data

func (bt heapItemType) Kind() Kind {
	return HeapItemKind
}

func (bt heapItemType) TypeID() TypeID {
	return typeid("heapitem")
}

func (bt heapItemType) String() string {
	return "heapitem"
}

func (bt heapItemType) Elem() Type {
	panic("heapItemType has no elem type")
}

func (bt heapItemType) GetPkgPath() string {
	panic("heapItemType has no package path")
}

func (bt heapItemType) IsNamed() bool {
	panic("heapItemType has no property called named")
}

// ----------------------------------------
// tupleType

type tupleType struct {
	Elts []Type

	typeid TypeID
	stored bool // read back from the store, see typeIDWriter.
}

func (tt *tupleType) Kind() Kind {
	return TupleKind
}

func (tt *tupleType) TypeID() TypeID {
	if tt.typeid.IsZero() {
		w := typeIDWriter{stored: tt.stored}
		w.write("(")
		for i, et := range tt.Elts {
			if i != 0 {
				w.write(",")
			}
			w.write(et.TypeID().String())
		}
		w.write(")")
		tt.typeid = w.typeID()
	}
	return tt.typeid
}

func (tt *tupleType) String() string {
	return typeString(tt)
}

func (tt *tupleType) Elem() Type {
	panic("tupleType has no singular elem type")
}

func (tt *tupleType) GetPkgPath() string {
	panic("typleType has no package path")
}

func (tt *tupleType) IsNamed() bool {
	panic("typleType has no property called named")
}

// ----------------------------------------
// RefType

type RefType struct {
	ID  TypeID
	Mut bool `json:",omitempty"` // refers to the `mut` form of a declared type.
}

func (RefType) Kind() Kind {
	return RefTypeKind
}

func (rt RefType) TypeID() TypeID {
	return rt.ID
}

func (rt RefType) String() string {
	return fmt.Sprintf("RefType{%v}", rt.ID)
}

func (rt RefType) Elem() Type {
	panic("RefType has no elem type")
}

func (rt RefType) GetPkgPath() string {
	panic("RefType has no package path")
}

func (rt RefType) IsNamed() bool {
	panic("RefType has no property called named")
}

// ----------------------------------------
// Kind

type Kind uint

const (
	InvalidKind Kind = iota
	BoolKind
	StringKind
	IntKind
	Int8Kind
	Int16Kind
	Int32Kind
	Int64Kind
	UintKind
	Uint8Kind
	Uint16Kind
	Uint32Kind
	Uint64Kind
	Float32Kind
	Float64Kind
	BigintKind // not in go.
	BigdecKind // not in go.
	// UintptrKind
	ArrayKind
	SliceKind
	PointerKind
	StructKind
	PackageKind // not in go.
	InterfaceKind
	ChanKind
	FuncKind
	MapKind
	TypeKind // not in go.
	// UnsafePointerKind
	BlockKind    // not in go.
	HeapItemKind // not in go.
	TupleKind    // not in go.
	RefTypeKind  // not in go.
)

// ----------------------------------------
// main type-assertion functions.

// Only for runtime debugging.
// One of them can be nil, and this lets uninitialized primitives
// and others serve as empty values.  See doOpAdd()
// usage: if debug { debugAssertSameTypes() }
func debugAssertSameTypes(lt, rt Type) {
	if lt == nil && rt == nil {
		// both are nil.
	} else if lt == nil || rt == nil {
		// one is nil.  see function comment.
	} else if lt.Kind() == rt.Kind() &&
		isUntyped(lt) || isUntyped(rt) {
		// one is untyped of same kind.
	} else if lt.Kind() == rt.Kind() &&
		isDataByte(lt) {
		// left is databyte of same kind,
		// specifically for assignments.
		// TODO: make another function
		// and remove this case?
	} else if lt.TypeID() == rt.TypeID() {
		// non-nil types are identical.
	} else {
		debug.Errorf(
			"incompatible operands in binary expression: %s and %s",
			lt.String(),
			rt.String(),
		)
	}
}

// Only for runtime debugging.
// Like debugAssertSameTypes(), but more relaxed, for == and !=.
// usage: if debug { debugAssertEqualityTypes() }
func debugAssertEqualityTypes(lt, rt Type) {
	if lt == nil && rt == nil {
		// both are nil.
	} else if lt == nil || rt == nil {
		// one is nil.  see function comment.
	} else if lt.Kind() == rt.Kind() &&
		isUntyped(lt) || isUntyped(rt) {
		// one is untyped of same kind.
	} else if lt.Kind() == InterfaceKind &&
		isImplementedBy(nil, lt, rt) { // debug-only: never on a metered path
		// rt implements lt (and lt is nil interface).
	} else if rt.Kind() == InterfaceKind &&
		isImplementedBy(nil, rt, lt) {
		// lt implements rt (and rt is nil interface).
	} else if lt.TypeID() == rt.TypeID() {
		// non-nil types are identical.
	} else {
		debug.Errorf(
			"incompatible operands in binary (eql/neq) expression: %s and %s",
			lt.String(),
			rt.String(),
		)
	}
}

// ----------------------------------------
// misc

func isUntyped(t Type) bool {
	switch t {
	case UntypedBoolType, UntypedRuneType, UntypedBigintType, UntypedBigdecType, UntypedStringType:
		return true
	default:
		return false
	}
}

func isDataByte(t Type) bool {
	switch t {
	case DataByteType:
		return true
	default:
		return false
	}
}

// TODO move untyped const stuff to preprocess.go.
// TODO associate with ConvertTo() in documentation.
func defaultTypeOf(t Type) Type {
	switch t {
	case UntypedBoolType:
		return BoolType
	case UntypedRuneType:
		return Int32Type
	case UntypedBigintType:
		return IntType
	case UntypedBigdecType:
		return Float64Type
	case UntypedStringType:
		return StringType
	default:
		panic("unexpected type for default untyped const conversion")
	}
}

func fillEmbeddedName(ft *FieldType, nameSrc Expr) {
	if ft.Name != "" {
		return
	}
	// Derive the field name from the source expr, not ft.Type: an alias
	// (type Int = int) resolves away, so ft.Type would yield "int" instead
	// of the written "Int". An embedded field is always a (qualified/pointer)
	// type name, so unwrapping const/pointer layers lands on the NameExpr or
	// SelectorExpr that carries the name as written.
	x := nameSrc
	for {
		switch e := x.(type) {
		case *constTypeExpr, *ConstExpr:
			x = unconst(x)
			continue
		case *StarExpr:
			x = e.X
			continue
		case *MutTypeExpr:
			x = e.X
			continue
		case *NameExpr:
			ft.Name = e.Name
		case *SelectorExpr:
			ft.Name = e.Sel
		}
		break
	}
	if ft.Name == "" {
		panic(fmt.Sprintf("cannot derive embedded name for field type %s", ft.Type.String()))
	}
	ft.Embedded = true
}

// stampV3InterfaceMethods marks directly declared methods of a 0.10 interface
// as read-only (IfaceMethodRead) when not already marked IfaceMethodMut.
// Embedded interfaces (ft.Name == "") are untouched and retain their own
// methods' MutRecv marks through flattenInterfaceMethods.
func stampV3InterfaceMethods(fts []FieldType, isV3 bool) {
	if !isV3 {
		return
	}
	for i := range fts {
		if fts[i].Name != "" && fts[i].MutRecv == IfaceMethodUnknown {
			fts[i].MutRecv = IfaceMethodRead
		}
	}
}

// flattenInterfaceMethods expands embedded interfaces into their methods so
// Methods holds only concrete methods. Interface identity then equals the
// flattened method set (matching Go): the embed/alias spelling no longer
// leaks into the TypeID. Diamond embeds dedup; a same-name/different-type
// conflict can't reach here (go/types rejects it first), so the panic is a
// should-not-happen guard. Bounded: sources are already flattened+capped.
// pkgPath is the enclosing interface's package, used to qualify the identity
// of directly-declared unexported methods. Methods hoisted from an embedded
// interface keep their own origin package (the embed's PkgPath, or, if the
// embed is itself from another package, the method's already-stamped
// FieldType.PkgPath), so that an unexported method's (pkgpath, name) identity
// — and the sealed-interface guarantee it backs — survives flattening.
func flattenInterfaceMethods(fts []FieldType, pkgPath string) []FieldType {
	// Fast path: the common interface (interface{}, or one with only direct
	// methods) has nothing to flatten — return it as-is, skipping the dedup
	// map and per-method key building. Direct unexported methods need no
	// PkgPath stamp: idName falls back to the enclosing pkgPath at TypeID time.
	hasEmbed := slices.ContainsFunc(fts, func(ft FieldType) bool {
		return embeddedInterface(ft.Type) != nil
	})
	if !hasEmbed {
		return fts
	}
	out := make([]FieldType, 0, len(fts))
	seenModes := make([]uint8, 0, len(fts)) // bitmask of (1 << mutRecv) seen per method, order-independent
	// keyed on the package-qualified identity name: two same-named unexported
	// methods from different packages are distinct and must coexist.
	seen := make(map[string]int, len(fts))
	add := func(name Name, typ Type, origin string, mutRecv IfaceMethodMode) {
		ft := FieldType{Name: name, Type: typ, MutRecv: mutRecv}
		// Stamp only cross-package unexported methods; same-package ones stay
		// unstamped and rely on idName's fallback to the enclosing pkgPath,
		// matching the fast path (so both construction routes agree).
		if !isUpper(string(name)) && origin != pkgPath {
			ft.PkgPath = origin
		}
		key := ft.idName(pkgPath)
		if idx, ok := seen[key]; ok {
			prev := &out[idx]
			if prev.Type.TypeID() != typ.TypeID() {
				panic(fmt.Sprintf("duplicate method %s with conflicting types in interface", ft.stampedName()))
			}
			if !v3SameMarks(prev.Type, typ, nil) {
				panic(fmt.Sprintf("duplicate method %s with conflicting mut/scoped qualifiers in interface", ft.stampedName()))
			}
			seenModes[idx] |= 1 << mutRecv
			return
		}
		seen[key] = len(out)
		out = append(out, ft)
		seenModes = append(seenModes, 1<<mutRecv)
	}
	for i := range fts {
		if et := embeddedInterface(fts[i].Type); et != nil {
			for j := range et.Methods {
				m := et.Methods[j]
				// origin pkg: the method's own stamp (if already hoisted from
				// another package) else the embedded interface's package.
				origin := m.PkgPath
				if origin == "" {
					origin = et.PkgPath
				}
				add(m.Name, m.Type, origin, m.MutRecv)
			}
			continue
		}
		add(fts[i].Name, fts[i].Type, pkgPath, fts[i].MutRecv)
	}
	// Resolve diamond-embed MutRecv marks independent of embed order:
	// - Read + Mut (even with Unknown also present) -> conflict, refuse.
	// - Mut (+ optional Unknown) -> Mut.
	// - Unknown (+ optional Read) -> Unknown (do not falsely promise read-only).
	// - Read only -> Read.
	const (
		bitUnknown = 1 << IfaceMethodUnknown
		bitRead    = 1 << IfaceMethodRead
		bitMut     = 1 << IfaceMethodMut
	)
	for i, mask := range seenModes {
		if mask&bitRead != 0 && mask&bitMut != 0 {
			panic(fmt.Sprintf("duplicate method %s with conflicting mut qualifiers in interface", out[i].stampedName()))
		}
		switch {
		case mask&bitMut != 0:
			out[i].MutRecv = IfaceMethodMut
		case mask&bitUnknown != 0:
			out[i].MutRecv = IfaceMethodUnknown
		case mask&bitRead != 0:
			out[i].MutRecv = IfaceMethodRead
		}
	}
	return out
}

// isImplementedBy reports whether ot satisfies interface type it, charging the
// embedded-field BFS walk against gm (nil = unmetered; only off consensus
// paths). Runtime callers on attacker-reachable paths (e.g. Fprint's
// Stringer/error dispatch over a wide-embedding type) pass a non-nil meter so
// the walk is billed; see checkImplementedBy.
func isImplementedBy(gm store.GasMeter, it Type, ot Type) bool {
	switch cbt := baseOf(it).(type) {
	case *InterfaceType:
		return cbt.checkImplementedBy(gm, ot) == nil
	default:
		panic("should not happen")
	}
}

// Given a map of generic type names, match the tmpl type which
// might include generics with the spec type which is concrete
// with no generics, and update the lookup map or panic if error.
// specTypeval is Type if spec is TypeKind.
// NOTE: type-checking isn't strictly necessary here, as the resulting lookup
// map gets applied to produce the ultimate param and result types.
func specifyType(store Store, n Node, lookup map[Name]Type, tmpl Type, spec Type, specTypeval Type) {
	if isGeneric(spec) {
		panic("spec must not be generic")
	}
	if st, ok := spec.(*SliceType); ok && st.Vrd {
		spec = &SliceType{
			Elt: st.Elt,
			Vrd: false,
		}
	}
	switch ct := tmpl.(type) {
	case *PointerType:
		switch pt := baseOf(spec).(type) {
		case *PointerType:
			specifyType(store, n, lookup, ct.Elt, pt.Elt, nil)
		default:
			panic(fmt.Sprintf(
				"expected pointer kind but got %s",
				spec.Kind()))
		}
	case *ArrayType:
		switch at := baseOf(spec).(type) {
		case *ArrayType:
			specifyType(store, n, lookup, ct.Elt, at.Elt, nil)
		default:
			panic(fmt.Sprintf(
				"expected array kind but got %s",
				spec.Kind()))
		}
	case *SliceType:
		switch st := baseOf(spec).(type) {
		case PrimitiveType:
			if isGeneric(ct.Elt) {
				if st.Kind() == StringKind {
					specifyType(store, n, lookup, ct.Elt, Uint8Type, nil)
				} else {
					panic(fmt.Sprintf(
						"expected slice kind but got %s",
						spec.Kind()))
				}
			} else if ct.Elt != Uint8Type {
				panic(fmt.Sprintf(
					"expected slice kind but got %s",
					spec.Kind()))
			} else if st != StringType {
				panic(fmt.Sprintf(
					"expected slice kind (or string type) but got %s",
					spec.Kind()))
			}
		case *SliceType:
			specifyType(store, n, lookup, ct.Elt, st.Elt, nil)
		default:
			panic(fmt.Sprintf(
				"expected slice kind but got %s",
				spec.Kind()))
		}
	case *MapType:
		switch mt := baseOf(spec).(type) {
		case *MapType:
			specifyType(store, n, lookup, ct.Key, mt.Key, nil)
			specifyType(store, n, lookup, ct.Value, mt.Value, nil)
		default:
			panic(fmt.Sprintf(
				"expected map kind but got %s",
				spec.Kind()))
		}
	case *InterfaceType:
		if ct.Generic != "" {
			// tmpl is generic, so replace from lookup.
			if strings.HasSuffix(string(ct.Generic), ".(type)") {
				if spec.Kind() != TypeKind {
					panic(fmt.Sprintf(
						"generic <%s> requires type kind, got %v",
						ct.Generic,
						spec.Kind()))
				}
				generic := ct.Generic[:len(ct.Generic)-len(".(type)")]
				match, ok := lookup[generic]
				if ok {
					if match.TypeID() != specTypeval.TypeID() {
						panic(fmt.Sprintf(
							"expected %s for <%s> but got %s",
							match.String(),
							ct.Generic,
							specTypeval.String()))
					} else {
						return // ok
					}
				} else {
					lookup[generic] = specTypeval
					return // ok
				}
			} else if strings.HasSuffix(string(ct.Generic), ".Elem()") {
				if spec.Kind() == TypeKind {
					panic("generic <%s> does not expect type kind")
				}
				generic := ct.Generic[:len(ct.Generic)-len(".Elem()")]
				match, ok := lookup[generic]
				if ok {
					mustAssignableTo(store, n, spec, match.Elem())
					return // ok
				} else {
					// Panic here, because we don't know whether T
					// should be native or gno yet.
					// It may be possible to allow lazy specification
					// with some changes, but it isn't obvious.
					panic("T.Elem generic must follow specification of T")
					// lookup[generic] = specTypeval
					// return // ok
				}
			} else {
				match, ok := lookup[ct.Generic]
				if ok {
					mustAssignableTo(store, n, spec, match)
					return // ok
				} else {
					if isUntyped(spec) {
						spec = defaultTypeOf(spec)
					}
					lookup[ct.Generic] = spec
					return // ok
				}
			}
		} else {
			// TODO: handle generics in method signatures
			return // nothing to do
		}
	default:
		// ignore, no generics.
	}
}

// given the lookup map accumulated w/ specifyType(), apply the
// lookup map to derive the specific (composite) type from a
// generic template.  if the input tmpl has no generics, it is
// simply returned.  if a generic is not yet specified, panics.
func applySpecifics(lookup map[Name]Type, tmpl Type) (Type, bool) {
	switch ct := tmpl.(type) {
	case *PointerType:
		pte, ok := applySpecifics(lookup, ct.Elt)
		if !ok { // simply return
			return tmpl, false
		}
		return &PointerType{
			Elt: pte,
		}, true
	case *ArrayType:
		ate, ok := applySpecifics(lookup, ct.Elt)
		if !ok { // simply return
			return tmpl, false
		}
		return &ArrayType{
			Len: ct.Len,
			Elt: ate,
			Vrd: ct.Vrd,
		}, true
	case *SliceType:
		ste, ok := applySpecifics(lookup, ct.Elt)
		if !ok { // simply return
			return tmpl, false
		}
		return &SliceType{
			Elt: ste,
			Vrd: ct.Vrd,
		}, true
	case *MapType:
		mtk, okk := applySpecifics(lookup, ct.Key)
		mtv, okv := applySpecifics(lookup, ct.Value)
		if !okk && !okv { // simply return
			return tmpl, false
		}
		return &MapType{
			Key:   mtk,
			Value: mtv,
		}, true
	case *InterfaceType:
		if ct.Generic != "" {
			if strings.HasSuffix(string(ct.Generic), ".(type)") {
				// used for defining types by name via arg matching.
				return gTypeType, true
			} else {
				// used for capturing and distinguishing native vs gno
				// slice/array types, e.g. for "append".
				// TODO: implement .Elem() on TypeValues.
				generic := ct.Generic
				isElem := strings.HasSuffix(string(ct.Generic), ".Elem()")
				if isElem {
					generic = generic[:len(generic)-len(".Elem()")]
				}
				// Construct BlockStmt from map.
				// TODO: make arg type be this
				// to reduce redundant steps.
				pn := NewPackageNode("", "", nil)
				bs := new(BlockStmt)
				bs.InitStaticBlock(bs, pn)
				for n, t := range lookup {
					bs.Define(n, asValue(t))
				}
				m := NewMachine("", nil)
				// Parse generic to expr.
				gx := m.MustParseExpr(string(generic))
				gx = Preprocess(nil, bs, gx).(Expr)
				// Evaluate type from generic expression.
				tv := m.EvalStatic(bs, gx)
				m.Release()
				if isElem {
					return tv.GetType().Elem(), true
				} else {
					return tv.GetType(), true
				}
			}
		} else { // simply return
			// TODO: handle generics in method signatures
			return tmpl, false
		}
	default:
		// ignore, no generics.
		return tmpl, false
	}
}

// returns true if t is generic or has generic component.
func isGeneric(t Type) bool {
	switch ct := t.(type) {
	case FieldType:
		return isGeneric(ct.Type)
	case *PointerType:
		return isGeneric(ct.Elt)
	case *ArrayType:
		return isGeneric(ct.Elt)
	case *SliceType:
		return isGeneric(ct.Elt)
	case *MapType:
		return isGeneric(ct.Key) ||
			isGeneric(ct.Value)
	case *InterfaceType:
		// TODO: handle generics in method signatures
		return ct.Generic != ""
	default:
		return false
	}
}

// NOTE: runs at preprocess time but also runtime,
// for dynamic interface lookups.
// TODO: could this be more optimized for the runtime?
// are Go-style itables the solution or?
// callerPath: the path of package where selector node was declared.
//
// Returns:
//   - trail: the ValuePath steps from t down to n (embedded-field hops plus a
//     final field/method step); nil unless status == embedLookupFound.
//   - hasPtr: whether the trail crosses a pointer (a pointer field/receiver).
//   - rcvr: for a method, its declared receiver type (T for a value receiver,
//     *T for a pointer receiver); nil for a field.
//   - ft: the type n resolves to — the field's type for a field, or the
//     method's bound (receiver-stripped) function type for a method.
//   - status: how n resolved (found / none / ambiguous / access error).
//
// Implements Go spec §Selectors: x.f denotes the field or method at the
// shallowest depth in T where there is such an f; if there is not
// exactly one f with shallowest depth, the selector expression is
// illegal (embedLookupAmbiguous). The walk over the struct-embedding
// graph is breadth-first by depth with a global visited set, so each
// reachable type is processed at most once — O(reachable types), not
// O(paths), even for diamond-shaped or cyclic embedding. This keeps the
// MaxStructFields/MaxEmbedDepth walk-size analysis valid (see DEGEN9
// WideEmbed).
//
// Contract: trail != nil iff status == embedLookupFound (callers check
// only status and then use the trail unconditionally) — a
// same-spelled unexported name from another package is a distinct
// identity, so a gated candidate is skipped, never resolved; the walk
// reports embedLookupAccessError only when gated sightings were the
// only ones.
// gm meters the walk (OpCPUSlopeEmbedExpand per reachable type); nil is
// unmetered and belongs only off consensus paths. See checkImplementedBy.
func findEmbeddedFieldType(gm store.GasMeter, callerPath string, t Type, n Name) (
	trail []ValuePath, hasPtr bool, rcvr Type, ft Type, status embedLookupStatus,
) {
	w := newEmbedWalk(gm, t)
	return w.find(callerPath, n)
}

// find is findEmbeddedFieldType over the walk's root; several names may be
// looked up on the same walk (see checkImplementedBy).
func (w *embedWalk) find(callerPath string, n Name) (
	trail []ValuePath, hasPtr bool, rcvr Type, ft Type, status embedLookupStatus,
) {
	if w.root == nil {
		// e.g. nested pointers and pointers to interfaces
		// do not expose fields or methods.
		return
	}
	if it, ok := w.root.(*InterfaceType); ok {
		// Interface method sets are flat (interfaces only embed
		// interfaces), so delegate directly instead of running the
		// find-then-rebuild phases twice over the same methods.
		var accessError bool
		trail, hasPtr, rcvr, ft, accessError = it.FindEmbeddedFieldType(callerPath, n)
		switch {
		case accessError:
			status = embedLookupAccessError
		case trail != nil:
			status = embedLookupFound
		}
		return
	}
	hops, lstatus := w.lookup(callerPath, n)
	if lstatus != embedLookupFound {
		status = lstatus
		return
	}
	// Rebuilding the winning path grows with its depth (~hops²); bill it
	// per hop at the deep-end slope.
	chargeCPUGas(w.gm, OpCPUSlopeEmbedTrailHop*int64(len(hops)))
	var accessError bool
	trail, hasPtr, rcvr, ft, accessError = buildEmbeddedTrail(callerPath, w.t, n, hops)
	switch {
	case accessError:
		trail, hasPtr, rcvr, ft = nil, false, nil, nil
		status = embedLookupAccessError
	case trail != nil:
		status = embedLookupFound
	}
	return
}

// isRestrictedName reports whether n is unexported and declared outside
// callerPath, making it inaccessible to the caller.
func isRestrictedName(n Name, declPkgPath, callerPath string) bool {
	return !isUpper(string(n)) && declPkgPath != callerPath
}

type embedLookupStatus int

const (
	embedLookupNone embedLookupStatus = iota
	embedLookupFound
	embedLookupAmbiguous
	embedLookupAccessError
)

// embedWalk is the breadth-first expansion of one root's embedding graph,
// one level per embedded struct field traversed. It is built lazily, one
// level at a time as lookups need to go deeper, and one walk serves lookups
// of many names on the same root (checkImplementedBy looks up every method).
//
//	type S struct{ A; B; X int }
//	type A struct{ C }
//	type B struct{ C }
//	type C struct{}
//
//	levels[0] = [S]        the root
//	levels[1] = [A, B]     S's embedded fields (X is not embedded)
//	levels[2] = [C]        reached via both A and B → multiples=true
//
// A lookup of n scans levels[1], then levels[2], … and stops at the first
// level with a provider; exactly one provider (and not multiples) resolves,
// more is ambiguous (Go spec §Selectors). Same-spelled unexported names from
// other packages are distinct identities: they never occupy a depth, but if
// a lookup ends with only such gated sightings the result is an access
// error. A type already reached at a shallower level is not re-added — any
// match through the deeper occurrence is shadowed anyway — which bounds the
// walk to O(reachable types) and guards embedding cycles.
type embedWalk struct {
	gm   store.GasMeter
	t    Type // as given to findEmbeddedFieldType (buildEmbeddedTrail needs it)
	root Type // canonEmbeddedType(t); nil exposes nothing

	// levels[d] is the set of types first reached at depth d; levels[0] is
	// the root alone. nil until the first root miss, so a depth-0 hit (the
	// common case) allocates no BFS state.
	levels [][]embedLookupEntry
	// seen maps every reached type to its index in the level currently
	// being built (a second same-depth sighting marks that entry
	// multiples) or -1 once its level is complete (a deeper sighting is
	// shadowed). One map for the whole walk: O(1) duplicate detection with
	// no per-level allocation.
	seen map[Type]int
	done bool // the last level had nothing to expand
}

// embedLookupEntry is one node of an embedWalk.
type embedLookupEntry struct {
	typ       Type        // canonical node; see canonEmbeddedType
	st        *StructType // struct to expand one level deeper; recorded by the scan that missed on typ
	hops      []uint16    // embedded-field indices from the root to typ
	multiples bool        // reachable by more than one same-depth path
}

// newEmbedWalk prepares a walk over t's embedding graph; nothing is built
// until the first lookup misses at depth 0.
func newEmbedWalk(gm store.GasMeter, t Type) embedWalk {
	return embedWalk{gm: gm, t: t, root: canonEmbeddedType(t)}
}

// lookup reports how n resolves on the walk's root: the unique shallowest
// accessible provider's hops (embedded-field indices from the root), or
// ambiguity when the shallowest providing level has more than one provider.
// Each level scanned is billed OpCPUSlopeEmbedScan per entry; building
// a level for the first time is billed separately in expand.
func (w *embedWalk) lookup(callerPath string, n Name) ([]uint16, embedLookupStatus) {
	notFound := func(gated bool) embedLookupStatus {
		if gated {
			return embedLookupAccessError
		}
		return embedLookupNone
	}
	// Depth 0: the root provides n directly — the common case.
	hit, sawGated, rootSt := resolveEmbedNode(callerPath, w.root, n)
	if hit {
		return nil, embedLookupFound
	}
	if rootSt == nil && w.levels == nil {
		// The root exposes no struct to expand, so nothing is reachable at
		// any depth: return without allocating the walk's BFS state at all.
		// rootSt is a property of the root, not of n (resolveEmbedNode only
		// returns nil on a hit, which returned above), so no later lookup on
		// this walk can build a level either. Keeps the primitive-root case
		// allocation-free — it is the hot one, since Fprint probes Stringer
		// and error on every printed value.
		return nil, notFound(sawGated)
	}
	if w.levels == nil {
		w.seen = map[Type]int{w.root: -1}
		w.levels = [][]embedLookupEntry{{{typ: w.root, st: rootSt}}}
	}
	// d starts at 1: depth 0 (the root) was just checked above; scanning
	// levels[0] again would only repeat that miss and bill one more scan.
	for d := 1; ; d++ {
		for d >= len(w.levels) {
			if !w.expand() {
				return nil, notFound(sawGated)
			}
		}
		// level: the distinct types first reached at depth d (built once,
		// shared by every name looked up on this walk).
		level := w.levels[d]
		// Re-scanning a built level is cheap per entry; the one-time build
		// was billed in expand (OpCPUSlopeEmbedExpand).
		chargeCPUGas(w.gm, OpCPUSlopeEmbedScan*int64(len(level)))
		found := false
		ambiguous := false
		var winner []uint16
		for i := range level {
			e := &level[i]
			hit, gated, st := resolveEmbedNode(callerPath, e.typ, n)
			sawGated = sawGated || gated
			if !hit {
				// A level is only expanded after a full scan missed on
				// every entry, so each entry's struct is on record by then.
				e.st = st
				continue
			}
			// A second provider at this depth — or one reachable via
			// two same-depth paths — makes n ambiguous.
			ambiguous = ambiguous || found || e.multiples
			if !found {
				winner = e.hops
			}
			found = true
		}
		if found {
			if ambiguous {
				return nil, embedLookupAmbiguous
			}
			return winner, embedLookupFound
		}
	}
}

// expand appends the next level — the embedded fields of every entry of the
// current last level — and reports whether there was one.
func (w *embedWalk) expand() bool {
	if w.done {
		return false
	}
	frontier := w.levels[len(w.levels)-1]
	var next []embedLookupEntry
	for i := range frontier {
		e := &frontier[i]
		if e.st == nil {
			continue
		}
		for j := range e.st.Fields {
			sf := &e.st.Fields[j]
			if !sf.Embedded {
				continue
			}
			child := canonEmbeddedType(sf.Type)
			if child == nil {
				continue
			}
			if k, ok := w.seen[child]; ok {
				if k >= 0 {
					// Second same-depth path to the same type: any
					// name it provides is not unique at this depth.
					next[k].multiples = true
				}
				continue // else reached at a shallower depth: shadowed
			}
			w.seen[child] = len(next)
			hops := make([]uint16, len(e.hops)+1)
			copy(hops, e.hops)
			hops[len(e.hops)] = uint16(j)
			next = append(next, embedLookupEntry{typ: child, hops: hops, multiples: e.multiples})
		}
	}
	if len(next) == 0 {
		w.done = true
		return false
	}
	// Bill the expansion once per type reached; scans are billed per lookup.
	chargeCPUGas(w.gm, OpCPUSlopeEmbedExpand*int64(len(next)))
	for i := range next {
		w.seen[next[i].typ] = -1 // level complete: deeper sightings are shadowed
	}
	w.levels = append(w.levels, next)
	return true
}

// canonEmbeddedType returns the canonical lookup node for an embedded
// field type or lookup root: at most one pointer layer is stripped
// (embedded fields are T or *T, and pointers to declared types and
// structs are transparent for field/method exposure). Returns nil for
// types that expose nothing (e.g. nested pointers, pointers to
// interfaces).
func canonEmbeddedType(t Type) Type {
	if pt, ok := t.(*PointerType); ok {
		switch pt.Elt.(type) {
		case *DeclaredType, *StructType:
			return pt.Elt
		}
		return nil
	}
	return t
}

// resolveEmbedNode reports whether node typ provides n at its own depth
// — as a method on a declared type along its wrapper spine, a direct
// struct field, or an interface method — without traversing any
// embedded field. A same-spelled unexported name from another package
// is a distinct identity: it is not a hit but sets gated, and the walk
// keeps going so an accessible match elsewhere (same spine or deeper)
// can still resolve. When typ does not provide n, st is the underlying
// struct to expand one embedding level deeper (nil when there is none).
func resolveEmbedNode(callerPath string, typ Type, n Name) (hit, gated bool, st *StructType) {
	// A cycle along the wrapper spine must revisit a *DeclaredType
	// (the Base of a DeclaredType is never another DeclaredType), so
	// tracking those suffices to guard degenerate wrapper cycles like
	// type A *B; type B *A, which provide nothing. The buffer stays on
	// the stack for ordinary spines.
	var declBuf [8]*DeclaredType
	seenDecls := declBuf[:0]
	t := typ
	for {
		switch ct := t.(type) {
		case *DeclaredType:
			if slices.Contains(seenDecls, ct) {
				return false, gated, nil
			}
			seenDecls = append(seenDecls, ct)
			// Search direct methods via O(1) name lookup.
			if _, ok := ct.lookupMethod(n); ok {
				if !isRestrictedName(n, ct.PkgPath, callerPath) {
					return true, gated, nil
				}
				gated = true // fall through to the base search.
			}
			t = ct.Base
		case *PointerType:
			// Pointers to declared types and structs expose embedded
			// methods and fields; other pointers expose nothing.
			if t = canonEmbeddedType(ct); t == nil {
				return false, gated, nil
			}
		case *StructType:
			for i := range ct.Fields {
				if ct.Fields[i].Name == n {
					if !isRestrictedName(n, ct.PkgPath, callerPath) {
						return true, gated, nil
					}
					gated = true // embedded fields may still provide n.
					break
				}
			}
			return false, gated, ct
		case *InterfaceType:
			// Interface method sets are flattened at construction, so
			// the scan is O(methods); it applies the same gated-name
			// rule against each method's origin package.
			tr, _, _, _, ae := ct.FindEmbeddedFieldType(callerPath, n)
			return tr != nil, gated || ae, nil
		default:
			return false, gated, nil
		}
	}
}

// buildEmbeddedTrail constructs the ValuePath trail for the unique
// match found by embedWalk.lookup by re-walking the single
// winning path: hops are embedded-field indices, one per struct level;
// declared-type and pointer wrappers between levels contribute no hop
// but transform the trail (depth bumps and pointer derefs). The trail
// is freshly allocated and may be modified by callers.
func buildEmbeddedTrail(callerPath string, t Type, n Name, hops []uint16) (
	trail []ValuePath, hasPtr bool, rcvr Type, field Type, accessError bool,
) {
	switch ct := t.(type) {
	case *PointerType:
		elt := canonEmbeddedType(ct)
		if elt == nil {
			// Nested pointers and pointers to interfaces
			// do not expose their methods.
			return
		}
		trail, hasPtr, rcvr, field, accessError = buildEmbeddedTrail(callerPath, elt, n, hops)
		if trail == nil || accessError {
			return
		}
		hasPtr = true // ct *is* a pointer.
		applyPointerDeref(trail)
		return
	case *DeclaredType:
		if len(hops) == 0 {
			// A gated (same-spelled unexported foreign) method is a
			// distinct identity: skip it and keep building through the
			// base, mirroring resolveEmbedNode.
			if i, ok := ct.lookupMethod(n); ok &&
				!isRestrictedName(n, ct.PkgPath, callerPath) {
				fv := ct.Canonical().Methods[i].V.(*FuncValue)
				// NOTE: makes code simple but requires preprocessor's
				// Store to pre-load method types.
				mt := fv.GetType(nil)
				rt := mt.Params[0].Type
				var vp ValuePath
				if _, isPtr := rt.(*PointerType); isPtr {
					vp = NewValuePathPtrMethod(i, n)
				} else {
					vp = NewValuePathValMethod(i, n)
				}
				return []ValuePath{vp}, false, rt, mt.BoundType(), false
			}
		}
		// Otherwise, build through base.
		trail, hasPtr, rcvr, field, accessError = buildEmbeddedTrail(callerPath, ct.Base, n, hops)
		if trail == nil {
			return nil, false, nil, nil, accessError
		}
		switch trail[0].Type {
		case VPInterface:
			return
		case VPField, VPDerefField:
			if debug {
				if trail[0].Depth != 0 && trail[0].Depth != 2 {
					panic("should not happen")
				}
			}
			trail[0].SetDepth(trail[0].Depth + 1)
			return
		default:
			panic("should not happen")
		}
	case *StructType:
		if len(hops) == 0 {
			// Terminal: a direct field of the struct. A gated field is
			// a distinct identity, not a match (see resolveEmbedNode).
			for i := range ct.Fields {
				sf := &ct.Fields[i]
				if sf.Name == n &&
					!isRestrictedName(n, ct.PkgPath, callerPath) {
					vp := NewValuePathField(0, uint16(i), n)
					return []ValuePath{vp}, false, nil, sf.Type, false
				}
			}
			return // should not happen for phase-1 winners
		}
		sf := &ct.Fields[hops[0]]
		trail, hasPtr, rcvr, field, accessError = buildEmbeddedTrail(callerPath, sf.Type, n, hops[1:])
		if trail == nil || accessError {
			return
		}
		vp := NewValuePathField(0, hops[0], sf.Name)
		trail = append([]ValuePath{vp}, trail...)
		return
	case *InterfaceType:
		return ct.FindEmbeddedFieldType(callerPath, n)
	default:
		return
	}
}

// GetPkgID returns the cached PkgID for this DeclaredType, computing
// it lazily on first call from PkgPath.
func (dt *DeclaredType) GetPkgID() PkgID {
	if dt.pkgID.IsZero() {
		dt.pkgID = PkgIDFromPkgPath(dt.PkgPath)
	}
	return dt.pkgID
}

// GetPkgID returns the cached PkgID for this StructType, computing
// it lazily on first call from PkgPath. Returns zero PkgID for
// anonymous structs declared in PkgPath="" contexts.
func (st *StructType) GetPkgID() PkgID {
	if st.PkgPath == "" {
		return PkgID{}
	}
	if st.pkgID.IsZero() {
		st.pkgID = PkgIDFromPkgPath(st.PkgPath)
	}
	return st.pkgID
}

// getDeclaredPkgID walks Pointer/Declared/Struct type wrappers to
// find the outermost named type's PkgID via cached lookups.
// Returns zero PkgID for unnamed composites and PkgPath=""
// anonymous types. Used by the allocator's construction-time check
// (Allocator.checkConstructionTime).
func getDeclaredPkgID(t Type) PkgID {
	for {
		switch tt := t.(type) {
		case *PointerType:
			t = tt.Elt
			continue
		case *DeclaredType:
			return tt.GetPkgID()
		case *StructType:
			return tt.GetPkgID()
		default:
			return PkgID{}
		}
	}
}

// ----------------------------------------
// Type text

const (
	// maxTypeTextBytes cuts the text of one type, which can run before its id
	// is built. On a type the source builds, text runs past its id by at most a
	// quarter, so one under maxTypeIDBytes prints whole. A RefType part prints 9
	// bytes past its id, and only before fillType replaces it.
	maxTypeTextBytes = 2 * maxTypeIDBytes

	// maxExprTypeTextBytes cuts a type's text inside an expression's text, where
	// four source bytes can repeat it. A transaction's error keeps only its first
	// 1024 bytes, so this cut never reaches one.
	maxExprTypeTextBytes = 1 << 10

	typeTextClipMark = "..."
)

// BoundedTypeText returns t's text, cut at limit bytes and marked if longer.
func BoundedTypeText(t Type, limit int) string {
	return boundedText(limit, func(mw *meteredWriter) { writeType(mw, t) })
}

// boundedText runs render, a writeType call, as one cut section of a writer
// over a strings.Builder, so a subtree repeated many times costs what it adds
// to the text and nothing once the text is full.
func boundedText(limit int, render func(*meteredWriter)) string {
	var b strings.Builder
	_ = streamTo(&b, func(mw *meteredWriter) { writeBounded(mw, limit, render) }) // a strings.Builder never fails a write
	return b.String()
}
