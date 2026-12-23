package gnolang

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	bm "github.com/gnolang/gno/gnovm/pkg/benchops"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/store/types"
)

const (
	// NativeCPUUversePrintInit is the base gas cost for the Print function.
	// The actual cost is 1800, but we subtract OpCPUCallNativeBody (424), resulting in 1376.
	//
	// NOTE: this was calibrated against the pre-refactor fmt.Sprintf/strings.Join
	// implementation (measured at ~1 element, folding that element's formatting
	// into the base). After the streaming refactor, per-byte formatting is priced
	// separately by streamOutputGas, so the true fixed base is much smaller and
	// 1376 is now a conservative over-estimate. Re-calibrating it — via the
	// benchmarkingnative pipeline on the reference hardware, not an off-box
	// microbenchmark — is a deliberate follow-up (see the ADR).
	NativeCPUUversePrintInit = 1376
)

// ----------------------------------------
// non-primitive builtin types

// gRuntimeErrorType is the VM-internal type used for runtime panics (nil
// pointer dereference, nil interface method call, etc.). It implements the
// Gno error interface so that recover().(error) works as in Go, whose
// runtime uses the same shape (`type plainError string` in runtime/error.go).
var gRuntimeErrorType = &DeclaredType{
	PkgPath: uversePkgPath,
	Name:    ".runtimeError",
	Base:    StringType,
	sealed:  true,
	// Error() method defined in makeUverseNode()
}

var gErrorType = &DeclaredType{
	PkgPath: uversePkgPath,
	Name:    "error",
	Base: &InterfaceType{
		PkgPath: uversePkgPath,
		Methods: []FieldType{
			{
				Name: "Error",
				Type: &FuncType{
					Params: nil,
					Results: []FieldType{
						{
							// Name: "",
							Type: StringType,
						},
					},
				},
			},
		},
	},
	sealed: true,
}

// IsErrorType returns true if the given type implements the error interface.
// This is useful for checking function return types without a TypedValue.
// gm meters the embedded-field BFS walk that error-satisfaction runs; runtime
// callers on attacker-reachable paths (e.g. result formatting over an
// attacker-declared return type) pass the tx meter so the walk is billed. nil
// is a no-op, for callers off any metered path.
func IsErrorType(gm types.GasMeter, t Type) bool {
	if t == nil {
		return false
	}
	return isImplementedBy(gm, gErrorType, t)
}

var gStringerType = &DeclaredType{
	PkgPath: uversePkgPath,
	Name:    "stringer",
	Base: &InterfaceType{
		PkgPath: uversePkgPath,
		Methods: []FieldType{
			{
				Name: "String",
				Type: &FuncType{
					Params: nil,
					Results: []FieldType{
						{
							// Name: "",
							Type: StringType,
						},
					},
				},
			},
		},
	},
	sealed: true,
}

var gAddressType = &DeclaredType{
	PkgPath: uversePkgPath,
	Name:    "address",
	Base:    StringType,
	sealed:  true,
	// methods defined in makeUverseNode()
}

var gRealmType = &DeclaredType{
	PkgPath: uversePkgPath,
	Name:    "realm",
	Base: &InterfaceType{
		PkgPath: uversePkgPath,
		Methods: []FieldType{
			{
				Name: "Address",
				Type: &FuncType{
					Params: nil,
					Results: []FieldType{{
						Type: gAddressType,
					}},
				},
			}, {
				Name: "PkgPath",
				Type: &FuncType{
					Params: nil,
					Results: []FieldType{{
						Type: StringType,
					}},
				},
			}, { // gets filled in init() below.
				Name: "Previous",
				Type: &FuncType{
					Params: nil,
					Results: []FieldType{{
						Type: nil,
					}},
				},
			}, {
				Name: "IsCode",
				Type: &FuncType{
					Params:  nil,
					Results: []FieldType{{Type: BoolType}},
				},
			}, {
				Name: "IsUser",
				Type: &FuncType{
					Params:  nil,
					Results: []FieldType{{Type: BoolType}},
				},
			}, {
				Name: "IsUserCall",
				Type: &FuncType{
					Params:  nil,
					Results: []FieldType{{Type: BoolType}},
				},
			}, {
				Name: "IsUserRun",
				Type: &FuncType{
					Params:  nil,
					Results: []FieldType{{Type: BoolType}},
				},
			}, {
				Name: "IsEphemeral",
				Type: &FuncType{
					Params:  nil,
					Results: []FieldType{{Type: BoolType}},
				},
			}, {
				Name: "IsCurrent",
				Type: &FuncType{
					Params:  nil,
					Results: []FieldType{{Type: BoolType}},
				},
			}, { // result type gets filled in init() below.
				Name: "Sub",
				Type: &FuncType{
					Params: []FieldType{{Name: "subpath", Type: StringType}},
					Results: []FieldType{{
						Type: nil,
					}},
				},
			}, {
				Name: "Subpath",
				Type: &FuncType{
					Params:  nil,
					Results: []FieldType{{Type: StringType}},
				},
			}, {
				// Seal marker: a dot-named method that user code cannot
				// declare (Gno's parser rejects identifiers starting with
				// `.`). Forces any concrete type that satisfies `realm`
				// to be defined by the runtime — i.e., only `.grealm`.
				Name: ".seal",
				Type: &FuncType{Params: nil, Results: nil},
			}, {
				Name: "String",
				Type: &FuncType{
					Params: nil,
					Results: []FieldType{{
						Type: StringType,
					}},
				},
			},
		},
	},
	sealed: true,
}

var gConcreteRealmType = &DeclaredType{
	PkgPath: uversePkgPath,
	Name:    ".grealm",
	Base: &StructType{
		PkgPath: uversePkgPath,
		Fields: []FieldType{
			{Name: "addr", Type: gAddressType},
			{Name: "pkgPath", Type: StringType},
			// prev is *.grealm (PointerKind) so equality is identity
			// and the chain terminates cleanly at a nil PointerValue.
			// Type pointer-patched in init() below once
			// gConcreteRealmPtrType is visible.
			{Name: "prev", Type: nil},
			// subpath/parent are set only on sub-tokens minted by
			// Sub(). parent is *.grealm like prev (type patched in
			// init() below); it anchors IsCurrent/cross staleness
			// checks to the minting cur and is not exposed via
			// Previous(). Values that predate these fields carry the
			// legacy 3-field shape — read them only through
			// realmSubpathOf/realmParentOf, which treat missing
			// fields as zero.
			{Name: "subpath", Type: StringType},
			{Name: "parent", Type: nil},
		},
	},
	sealed: true,
	// methods defined in makeUverseNode()
}

// Field indices into the .grealm StructValue. Values constructed before
// the sub-realm extension carry only the first three.
const (
	realmFieldAddr    = 0
	realmFieldPkgPath = 1
	realmFieldPrev    = 2
	realmFieldSubpath = 3
	realmFieldParent  = 4
)

// subRealmSep joins a host pkgpath and a subpath in a sub-realm token's
// synthesized pkgpath ("host#subpath"). '#' is reserved in package
// paths (rejected at ValidateMemPackageAny) so no real package can
// collide, and it is kept distinct from ':', which gnoweb uses as its
// URL path/render-args separator. chain.assertValidSubpath mirrors this.
const subRealmSep = "#"

// Singleton pointer type for *.grealm. Allocated once so TypeID memoization
// is stable across the realm machinery.
var gConcreteRealmPtrType = &PointerType{Elt: gConcreteRealmType}

// newRealmHIVPointer builds a *.grealm captured-realm TypedValue from
// (addr, pkgPath, prevField). All callers that produce a realm value go
// through this helper to keep the HIV+PointerValue construction in one
// place.
func newRealmHIVPointer(alloc *Allocator, addr, pkgPath string, prevField TypedValue) TypedValue {
	// Primaries carry the 3-field shape; only Sub() mints the 5-field
	// form (see newSubRealmHIVPointer). This keeps the per-crossing
	// mint lean, and readers of fields ≥3 go through
	// realmSubpathOf/realmParentOf, which treat missing fields as zero.
	return newRealmHIVFromFields(alloc, []TypedValue{
		{T: gAddressType, V: StringValue(addr)},
		{T: StringType, V: StringValue(pkgPath)},
		prevField,
	})
}

// newSubRealmHIVPointer is newRealmHIVPointer plus the sub-token fields:
// subpath (non-empty by construction) and parentField, the minting cur
// (stored like prev: a *.grealm-typed value whose PointerValue base is
// the parent HIV).
func newSubRealmHIVPointer(alloc *Allocator, addr, pkgPath string, prevField TypedValue, subpath string, parentField TypedValue) TypedValue {
	return newRealmHIVFromFields(alloc, []TypedValue{
		{T: gAddressType, V: StringValue(addr)},
		{T: StringType, V: StringValue(pkgPath)},
		prevField,
		{T: StringType, V: StringValue(subpath)},
		parentField,
	})
}

func newRealmHIVFromFields(alloc *Allocator, fields []TypedValue) TypedValue {
	// Realm-handle values are ephemeral and forbidden from
	// persistence (see refusePersistRealmHIV). They never reach
	// assignNewObjectID or saveObject — so deliberately don't
	// stamp PkgID here. Any attempt to persist them is caught by
	// the refuse-persist guard with a clearer error than what
	// cross-realm finalize would produce.
	//
	// alloc.NewHeapItem would stamp PkgID = currentRealmID, which
	// routes through cross-realm finalize. Inline-construct the
	// HeapItemValue instead, doing accounting but no stamp.
	//
	// Charge what GCVisitorFn counts for the value built below, one call
	// per object: the pointer, the heap item, the struct and its fields.
	alloc.AllocatePointer()
	alloc.AllocateHeapItem()
	alloc.AllocateStruct()
	alloc.AllocateStructFields(int64(len(fields)))
	var values int64
	for _, f := range fields {
		if f.V != nil {
			values += f.V.GetShallowSize()
		}
	}
	alloc.Allocate(values)
	sv := &StructValue{Fields: fields}
	hiv := &HeapItemValue{Value: TypedValue{T: gConcreteRealmType, V: sv}}
	return TypedValue{
		T: gConcreteRealmPtrType,
		V: PointerValue{TV: &hiv.Value, Base: hiv, Index: 0},
	}
}

// detachedRealmCopy returns rlm's fields under a fresh HIV with a
// sub-token's parent cleared, so the copy is never current.
func detachedRealmCopy(alloc *Allocator, store Store, rlm TypedValue) TypedValue {
	sv := derefRealmStruct(store, &rlm)
	if sv == nil {
		// Never return rlm itself: it may be a live cur.
		panic("detachedRealmCopy: value is not a realm struct")
	}
	fields := make([]TypedValue, len(sv.Fields))
	copy(fields, sv.Fields)
	if len(fields) > realmFieldParent {
		fields[realmFieldParent] = TypedValue{}
	}
	return newRealmHIVFromFields(alloc, fields)
}

// realmSubpathOf returns the sub-token subpath, or "" for primary curs
// and legacy 3-field values.
func realmSubpathOf(sv *StructValue) string {
	if sv == nil || len(sv.Fields) <= realmFieldSubpath {
		return ""
	}
	return sv.Fields[realmFieldSubpath].GetString()
}

// realmParentOf returns the sub-token's internal parent HIV (the cur it
// was minted from), or nil for primary curs and legacy 3-field values.
func realmParentOf(sv *StructValue) *HeapItemValue {
	if sv == nil || len(sv.Fields) <= realmFieldParent {
		return nil
	}
	return realmHIV(&sv.Fields[realmFieldParent])
}

// gOriginRealmTV is the preprocess-time placeholder origin realm. It
// stands in for the per-tx EOA realm value during preprocess (when
// ctx.OriginCaller is not yet known) and is replaced at runtime entry
// by buildOriginRealm, which builds a real per-tx origin realm with
// addr=OriginCaller, pkgPath="", prev=truly-nil.
//
// Non-nil pointer (with empty fields) rather than a typed-nil: matches
// runtime.PreviousRealm()'s shape for EOA callers (a zero Realm struct,
// not a nil). Structural shape (Value.T == gConcreteRealmType AND prev
// field has V == nil) is the persistent marker — see isOriginRealmHIV.
var gOriginRealmTV TypedValue

// isOriginRealmHIV reports whether hiv is an origin / EOA-shaped realm
// value (prev field truly nil). The shape persists across AST serialize/
// load — both the preprocess placeholder and the per-tx origin satisfy
// the predicate. All realm values are forbidden from persistence (see
// errPersistRealm / refusePersistRealmHIV); origin realms are exempted
// from the panic only because they're the shared chain-root marker that
// captured curs transitively reference, not a user-stashable value.
func isOriginRealmHIV(store Store, hiv *HeapItemValue) bool {
	if hiv == nil || hiv.Value.T != gConcreteRealmType {
		return false
	}
	fillValueTV(store, &hiv.Value)
	sv, ok := hiv.Value.V.(*StructValue)
	if !ok || len(sv.Fields) < 3 {
		return false
	}
	// Sub-tokens are never origin-exempt, even with a truly-nil prev:
	// the exemption exists only for the shared chain-root marker, and
	// exempting a sub-token here would make it persistable.
	return sv.Fields[realmFieldPrev].V == nil && realmSubpathOf(sv) == ""
}

// errPersistRealm is the shared panic message for realm-value persistence
// refusals — kept as a const so the source of the string is single, and
// filetests can match it verbatim.
const errPersistRealm = "cannot persist realm value: realm values are ephemeral and tied to a call frame"

// refusePersistRealmHIV panics with errPersistRealm if hiv is a
// non-origin realm value. Used at every save/attach hook to keep the
// guard logic in one place.
func refusePersistRealmHIV(store Store, hiv *HeapItemValue) {
	if hiv == nil || isOriginRealmHIV(store, hiv) {
		return
	}
	if t := hiv.Value.T; t == gConcreteRealmType || t == gConcreteRealmPtrType {
		panic(errPersistRealm)
	}
}

// OriginCallerExtractor is set by the execctx package's init() so this
// package can read ctx.OriginCaller without importing execctx (which would
// be a cycle). Returns "" when no caller can be extracted.
var OriginCallerExtractor func(ctx any) string

// BuildOverridePrevField constructs a prev-field TypedValue for a captured
// realm whose addr/pkgPath have been overridden by testing.SetRealm with
// a CodeRealm. The prev carries the underlying-frame realm so that
// `cur.Previous()` after the override surfaces what X_getRealm surfaces
// as PreviousRealm of the override frame. Exposed for X_setContext.
func BuildOverridePrevField(addr, pkgPath string) TypedValue {
	return newRealmHIVPointer(nil, addr, pkgPath, TypedValue{})
}

// buildOriginRealm constructs a per-call origin realm matching what
// runtime.PreviousRealm() (via GetRealm) returns at the chain root for
// the same execution context: addr=OriginCaller; prev=truly-nil; pkgPath
// is "" for MsgCall / QueryEval / AddPkg, and is the /e/<addr>/run path
// for MsgRun. The MsgRun case is the one that keeps cur.Previous() in
// agreement with runtime.PreviousRealm() inside callees of `/e/` main —
// closing the IsUserCall() spoof gap. Fresh per call because OriginCaller
// can change between init() and main() within the same Machine (the test
// framework sets it after RunMemPackage but before RunMainMaybeCrossing),
// so a cached origin built at init time would be stale when main runs.
func buildOriginRealm(m *Machine) TypedValue {
	var addr string
	if OriginCallerExtractor != nil && m.Context != nil {
		addr = OriginCallerExtractor(m.Context)
	}
	var pkgPath string
	if len(m.Frames) > 0 {
		bp := m.Frames[0].LastPackage
		if bp != nil && IsEphemeralPath(bp.PkgPath) {
			pkgPath = bp.PkgPath
		}
	}
	return newRealmHIVPointer(m.Alloc, addr, pkgPath, TypedValue{})
}

// NOTE: this init() must run before makeUverseNode() (called from the init
// at the bottom of this file) so type-id memoization sees the patched
// prev-field type.
func init() {
	gRealmPrevious := gRealmType.Base.(*InterfaceType).GetMethodFieldType("Previous")
	gRealmPrevious.Type.(*FuncType).Results[0].Type = gRealmType

	// Patch the prev and parent fields' types (forward references; see
	// the field declarations above).
	gConcreteRealmType.Base.(*StructType).Fields[realmFieldPrev].Type = gConcreteRealmPtrType
	gConcreteRealmType.Base.(*StructType).Fields[realmFieldParent].Type = gConcreteRealmPtrType

	// Patch Sub's result type (forward reference like Previous above).
	gRealmSub := gRealmType.Base.(*InterfaceType).GetMethodFieldType("Sub")
	gRealmSub.Type.(*FuncType).Results[0].Type = gRealmType

	// Build the global placeholder origin realm now that types are wired.
	gOriginRealmTV = newRealmHIVPointer(nil, "", "", TypedValue{})
}

// OriginRealmTV returns the typed-nil *.grealm used as the prev seed for
// realm captures at the top of the cross-call chain. Exposed for callers
// outside this package (e.g., pkg/test/test.go).
func OriginRealmTV() TypedValue { return gOriginRealmTV }

// NewOriginRealmTV builds a FRESH origin-shape realm value (addr="",
// pkgPath="", prev=truly-nil) backed by a brand-new *HeapItemValue. Use
// this when the caller intends to write to the cur (e.g. test frames
// that may receive testing.SetRealm overrides) — mutating the
// gOriginRealmTV-backed struct in place would corrupt the global
// placeholder for every subsequent caller. The shape still satisfies
// isOriginRealmHIV (prev truly-nil), so persistence guards continue
// to exempt it.
func NewOriginRealmTV(alloc *Allocator) TypedValue {
	return newRealmHIVPointer(alloc, "", "", TypedValue{})
}

// NewConcreteRealm builds a captured realm value as a pointer-typed
// TypedValue. Equality (PointerKind ==) is pointer-identity: two captured
// curs compare equal iff they reference the same *HeapItemValue — i.e.,
// the same cross-call snapshot. This is what makes a stashed cur
// unforgeable. Persistence of these values is forbidden.
func NewConcreteRealm(alloc *Allocator, pkgPath string, prev TypedValue) TypedValue {
	prevField := gOriginRealmTV
	if pv, ok := prev.V.(PointerValue); ok && pv.TV != nil {
		prevField = TypedValue{T: gConcreteRealmPtrType, V: pv}
	}
	return newRealmHIVPointer(alloc, string(DerivePkgBech32Addr(pkgPath)), pkgPath, prevField)
}

// MakeRealmValue builds a captured realm value with the given addr,
// pkgPath, and prev. Unlike NewConcreteRealm, addr is taken verbatim
// (not derived from pkgPath) so callers can construct UserRealm-shaped
// values (pkgPath="") with arbitrary addresses. Used by the testing
// stdlib to expose an explicit cur-value constructor — see X_makeRealm.
func MakeRealmValue(alloc *Allocator, addr, pkgPath string, prev TypedValue) TypedValue {
	prevField := gOriginRealmTV
	if pv, ok := prev.V.(PointerValue); ok && pv.TV != nil {
		prevField = TypedValue{T: gConcreteRealmPtrType, V: pv}
	}
	return newRealmHIVPointer(alloc, addr, pkgPath, prevField)
}

// subRealmPathError validates Sub()'s subpath rules plus the
// derivation-safety asserts. Returns "" when valid. The rules are
// deliberately strict and frozen at introduction (loosening later is
// additive; tightening later would strand funds at addresses derived
// from now-legal subpaths):
//
//   - subpath matches segment ("/" segment)*, segment =
//     [a-z0-9] ([a-z0-9_.-]* [a-z0-9])? — lowercase-alphanumeric
//     segments, "/"-separated, with "_.-" allowed only inside a
//     segment. This excludes uppercase, whitespace, control bytes,
//     non-ASCII (so no NFC/NFD or RTL-override address ambiguity),
//     the "#" separator and NUL, empty segments (leading/trailing/
//     double "/"), edge punctuation, and ".."/"." path-traversal
//     segments.
//   - the host contains no "#" (forecloses nested synthesis).
//   - the synthesized "host#subpath" is ≤ 256 bytes total (the pkgpath
//     limit — keeps downstream pkgpath-sized buffers valid) and is not
//     a DerivePkgBech32Addr run-path (defense in depth; unreachable
//     while the run-path regex stays "#"-free).
//
// Mirrored by chain.assertValidSubpath on the .gno side so
// DerivePkgSubAddr can never derive an address cur.Sub would refuse.
func subRealmPathError(host, subpath, synthesized string) string {
	switch {
	case subpath == "":
		return "Sub: subpath cannot be empty"
	case len(synthesized) > 256:
		return "Sub: synthesized pkgpath too long (max 256 bytes)"
	case strings.Contains(host, subRealmSep):
		return "Sub: receiver pkgpath is already synthesized or invalid"
	case !isValidSubpath(subpath):
		return "Sub: subpath must be '/'-separated segments of [a-z0-9], with '_.-' allowed inside a segment"
	}
	if _, ok := IsGnoRunPath(synthesized); ok {
		return "Sub: synthesized pkgpath must not be a run path"
	}
	return ""
}

// isValidSubpath reports whether s is segment ("/" segment)* per the
// grammar in subRealmPathError. Kept byte-oriented (no regex) so the
// .gno mirror is a straightforward transliteration.
func isValidSubpath(s string) bool {
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '/' {
			if !isValidSubpathSegment(s[start:i]) {
				return false
			}
			start = i + 1
		}
	}
	return true
}

func isValidSubpathSegment(seg string) bool {
	if seg == "" {
		return false
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		alnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if i == 0 || i == len(seg)-1 {
			if !alnum {
				return false
			}
			continue
		}
		if !alnum && c != '_' && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

// derefRealmStruct unwraps a realm TypedValue (pointer-typed *.grealm, or
// value-receiver form) to its underlying *StructValue. Returns nil when
// the TypedValue's shape doesn't match (no PointerValue/StructValue), so
// callers that don't know the shape can bail safely.
func derefRealmStruct(store Store, tv *TypedValue) *StructValue {
	if pv, ok := tv.V.(PointerValue); ok {
		if pv.TV == nil {
			return nil
		}
		fillValueTV(store, pv.TV)
		sv, _ := pv.TV.V.(*StructValue)
		return sv
	}
	sv, _ := tv.V.(*StructValue)
	return sv
}

// realmHIV extracts the underlying *HeapItemValue from a realm TypedValue.
// Since all .grealm methods are pointer-receiver (see DefineNativePtrMethod
// usage in makeUverseNode), the outer PointerValue+HIV wrapper survives
// dispatch and HIV identity is always available.
func realmHIV(tv *TypedValue) *HeapItemValue {
	pv, ok := tv.V.(PointerValue)
	if !ok {
		return nil
	}
	hiv, _ := pv.Base.(*HeapItemValue)
	return hiv
}

// realmIsCurrentOnMachine reports whether tv is the topmost crossing
// frame's Cur, by HIV pointer identity. Used by both .grealm.IsCurrent
// (informational) and installCrossingCur's cross path (authority) —
// these share a single semantic: rlm.IsCurrent() ⇔ cross(rlm) accepts.
//
// Pointer-receiver method dispatch preserves the outer PointerValue, so
// recvHIV is always populated for any realm value the language allows
// to flow into a method or function call. A nil HIV here means tv isn't
// a real realm value (e.g., zero-value/uninitialized) and the check
// rejects.
func realmIsCurrentOnMachine(m *Machine, tv *TypedValue) bool {
	recvHIV := realmHIV(tv)
	if recvHIV == nil {
		return false
	}
	// Sub-tokens are current iff their minting cur is: a sub-token's
	// own HIV is never a frame's Cur, so compare via the internal
	// parent reference instead. This relaxation is safe because the
	// synthesized pkgpath keeps pkgpath-keyed auth checks precise;
	// Sub()'s own entry guard deliberately does NOT use it (see
	// nativeSub).
	checkHIV := recvHIV
	if sv := derefRealmStruct(m.Store, tv); realmSubpathOf(sv) != "" {
		checkHIV = realmParentOf(sv)
		if checkHIV == nil {
			return false
		}
	}
	topHIV := topmostCrossingFrameCurHIV(m)
	return topHIV != nil && topHIV == checkHIV
}

// topmostCrossingFrameCurHIV returns the topmost crossing frame's Cur
// HIV, or nil when no crossing frame is live (see Machine.topCrossingCur
// for the walk). Shared by realmIsCurrentOnMachine (relaxed:
// parent-reference for sub-tokens) and nativeSub's entry guard (strict:
// receiver HIV directly).
func topmostCrossingFrameCurHIV(m *Machine) *HeapItemValue {
	cur, ok := m.topCrossingCur()
	if !ok {
		return nil
	}
	return realmHIV(&cur)
}

// PresentedRealmAt returns the presented identity at the given height of
// the live crossing chain: the topmost crossing frame's Cur at height 0,
// then one .prev per height step. Each prev slot holds the realm value
// presented at that crossing — cross(rlm) stores a copy of rlm's fields,
// sub-realm tokens included — which is what keeps unsafe.{Current,Previous}Realm
// in agreement with cur/cur.Previous() for sub-identities. ok is false
// when no crossing frame carries a Cur, when the value at the requested
// height is the origin-shaped terminal (own prev truly-nil; the
// stage-dependent boundary answers belong to the caller's legacy
// fallback), or when a value in the chain is not realm-shaped.
func PresentedRealmAt(m *Machine, height int) (addr, pkgPath string, ok bool) {
	v, ok := m.topCrossingCur()
	if !ok {
		return "", "", false
	}
	for h := 0; h <= height; h++ {
		sv := derefRealmStruct(m.Store, &v)
		if sv == nil || len(sv.Fields) <= realmFieldPrev {
			return "", "", false // non-realm shape
		}
		prev := sv.Fields[realmFieldPrev]
		if prev.T == nil {
			return "", "", false // origin terminal
		}
		if h == height {
			return sv.Fields[realmFieldAddr].GetString(),
				sv.Fields[realmFieldPkgPath].GetString(),
				true
		}
		v = prev
	}
	return "", "", false // unreachable
}

// realmIsEphemeral reports whether pkgPath matches the ephemeral pattern
// "domain/e/...". Mirrors chain/runtime.Realm.IsEphemeral.
func realmIsEphemeral(pkgPath string) bool {
	if pkgPath == "" {
		return false
	}
	idx := strings.Index(pkgPath, "/e/")
	if idx == -1 || len(pkgPath) <= idx+3 {
		return false
	}
	// Domain segment must not itself contain a '/'.
	return !strings.Contains(pkgPath[:idx], "/")
}

// realmIsUserRun reports whether (addr, pkgPath) represents a user-run
// ephemeral realm: pkgPath == "<domain>/e/<addr>/run". Mirrors
// chain/runtime.Realm.IsUserRun.
func realmIsUserRun(addr, pkgPath string) bool {
	before, _, ok := strings.Cut(pkgPath, "/")
	if !ok {
		return false
	}
	return pkgPath == before+"/e/"+addr+"/run"
}

// ----------------------------------------
// Uverse package

var (
	uverseNode  *PackageNode
	uverseValue *PackageValue
	uverseInit  = uverseUninitialized
)

const (
	uverseUninitialized = iota
	uverseInitializing
	uverseInitialized
)

func init() {
	// Skip Uverse init during benchmarking to load stdlibs in the benchmark main function.
	if !bm.Enabled {
		// Call Uverse() so we initialize the Uverse node ahead of any calls to the package.
		Uverse()
	}
}

const uversePkgPath = ".uverse"

// UverseNode returns the uverse PackageValue.
// If called while initializing the UverseNode itself, it will return an empty
// PackageValue.
func Uverse() *PackageValue {
	switch uverseInit {
	case uverseUninitialized:
		uverseInit = uverseInitializing
		makeUverseNode()
		uverseInit = uverseInitialized
	case uverseInitializing:
		return &PackageValue{}
	}

	return uverseValue
}

// UverseNode returns the uverse PackageNode.
// If called while initializing the UverseNode itself, it will return an empty
// PackageNode.
func UverseNode() *PackageNode {
	switch uverseInit {
	case uverseUninitialized:
		uverseInit = uverseInitializing
		makeUverseNode()
		uverseInit = uverseInitialized
	case uverseInitializing:
		// Return an empty stub; set location so debug code
		// can identify it as the uverse package.
		pn := &PackageNode{}
		pn.SetLocation(PackageNodeLocation(uversePkgPath))
		return pn
	}

	return uverseNode
}

// pushNewSlice pushes a slice of type t over av, of length l and capacity c,
// for the make and append natives. av is reachable only from the caller until
// the push, and NewSlice allocates, so av is anchored across that call. A
// caller that filled av under its own anchor pops it first; nothing allocates
// in between. See Allocator.anchors.
func (m *Machine) pushNewSlice(t Type, av *ArrayValue, l, c int) {
	m.Alloc.PushAnchorValue(av)
	sv := m.Alloc.NewSlice(av, 0, l, c)
	m.Alloc.PopAnchor()
	m.PushValue(TypedValue{T: t, V: sv})
}

func makeUverseNode() {
	// NOTE: uverse node is hidden, thus the leading dot in pkgPath=".uverse".
	uverseNode = NewPackageNode("uverse", uversePkgPath, nil)

	// temporary convenience functions.
	def := func(n Name, tv TypedValue) {
		uverseNode.Define2(true, n, tv.T, tv, NameSource{})
	}
	defNative := uverseNode.DefineNative
	defNativeMethod := uverseNode.DefineNativeMethod
	defNativePtrMethod := uverseNode.DefineNativePtrMethod

	// Primitive types
	undefined := TypedValue{}
	def("._", undefined)           // special, path is zero.
	def(iotaIdentifier, undefined) // special
	def("nil", undefined)
	def("bool", asValue(BoolType))
	def("byte", asValue(Uint8Type))
	def("float32", asValue(Float32Type))
	def("float64", asValue(Float64Type))
	def("int", asValue(IntType))
	def("int8", asValue(Int8Type))
	def("int16", asValue(Int16Type))
	def("int32", asValue(Int32Type))
	def("int64", asValue(Int64Type))
	def("rune", asValue(Int32Type))
	def("string", asValue(StringType))
	def("uint", asValue(UintType))
	def("uint8", asValue(Uint8Type))
	def("uint16", asValue(Uint16Type))
	def("uint32", asValue(Uint32Type))
	def("uint64", asValue(Uint64Type))
	def("error", asValue(gErrorType))
	def("any", asValue(&InterfaceType{}))
	def(".runtimeError", asValue(gRuntimeErrorType))
	defNativeMethod(Name(".runtimeError"), "Error",
		nil, // no params beyond receiver
		Flds( // results
			"", "string",
		),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(nil)
			m.PushValue(typedString(arg0.TV.GetString()))
		},
	)

	// Values
	def("true", untypedBool(true))
	def("false", untypedBool(false))

	// Functions
	defNative("append",
		Flds( // params
			"x", GenT("X", nil), // args[0]
			"args", Vrd(GenT("X.Elem()", nil)), // args[1]
		),
		Flds( // results
			"res", GenT("X", nil), // res
		),
		func(m *Machine) {
			arg0, arg1 := m.LastBlock().GetParams2(m.Store)
			// As a special case, if arg1 is a string type, first convert it into
			// a data slice type.
			if arg1.TV.T != nil && arg1.TV.T.Kind() == StringKind {
				arg1String := arg1.TV.GetString()
				// NOTE: this hack works because
				// arg1 PointerValue is not a pointer,
				// so the modification here is only local.
				newArrayValue := m.Alloc.NewDataArray(nil, len(arg1String))
				// The copy is reachable only from this Go local until append
				// returns, and the rest of append allocates, so anchor it
				// until then. See Allocator.anchors.
				m.Alloc.PushAnchorValue(newArrayValue)
				defer m.Alloc.PopAnchor()
				m.incrCPU(OpCPUSlopeCopyPrimitive * int64(len(arg1String)))
				copy(newArrayValue.Data, []byte(arg1String))
				arg1.TV = &TypedValue{
					T: m.Alloc.NewType(&SliceType{ // TODO: reuse
						Elt: Uint8Type,
						Vrd: true,
					}),
					V: m.Alloc.NewSlice(newArrayValue, 0, len(arg1String), len(arg1String)), // TODO: pool?
				}
			}
			arg0Type := arg0.TV.T
			arg1Type := arg1.TV.T
			switch arg0Value := arg0.TV.V.(type) {
			// ----------------------------------------------------------------
			// append(nil, ???)
			case nil:
				switch arg1Value := arg1.TV.V.(type) {
				// ------------------------------------------------------------
				// append(nil, nil)
				case nil: // no change
					m.PushValue(TypedValue{
						T: arg0Type,
						V: nil,
					})
					return

				// ------------------------------------------------------------
				// append(nil, *SliceValue)
				case *SliceValue:
					arg1Length := arg1Value.Length
					arg1Offset := arg1Value.Offset
					arg1Base := arg1Value.GetBase(m.Store)
					arg1EndIndex := arg1Offset + arg1Length

					if arg1Length == 0 { // no change
						m.PushValue(TypedValue{
							T: arg0Type,
							V: nil,
						})
						return
					} else if arg0Type.Elem().Kind() == Uint8Kind {
						// append(nil, *SliceValue) new data bytes ---
						arrayValue := m.Alloc.NewDataArray(nil, arg1Length)
						m.incrCPU(OpCPUSlopeCopyPrimitive * int64(arg1Length))
						if arg1Base.Data == nil {
							copyListToData(
								arrayValue.Data[:arg1Length],
								arg1Base.List[arg1Offset:arg1EndIndex])
						} else {
							copy(
								arrayValue.Data[:arg1Length],
								arg1Base.Data[arg1Offset:arg1EndIndex])
						}
						m.pushNewSlice(arg0Type, arrayValue, arg1Length, arg1Length)
						return
					} else {
						// append(nil, *SliceValue) new list ---------
						arrayValue := m.Alloc.NewListArray(nil, arg1Length)
						// The list is a Go local until pushed, and each
						// element copy allocates, so anchor it through
						// the copies. See Allocator.anchors.
						m.Alloc.PushAnchor(arrayValue.List)
						if arg1Length > 0 {
							m.incrCPU(OpCPUSlopeCopyElement * int64(arg1Length))
							for i := range arg1Length {
								arrayValue.List[i] = arg1Base.List[arg1Offset+i].Copy(m.Alloc, m.Store)
							}
						}
						m.Alloc.PopAnchor()
						m.pushNewSlice(arg0Type, arrayValue, arg1Length, arg1Length)
						return
					}
				default:
					panic("should not happen")
				}

			// ----------------------------------------------------------------
			// append(*SliceValue, ???)
			case *SliceValue:
				arg0Length := arg0Value.Length
				arg0Offset := arg0Value.Offset
				arg0Capacity := arg0Value.Maxcap
				arg0Base := arg0Value.GetBase(m.Store)
				// NOTE, ANY MODIFICATION TO arg0 SHOULD ALWAYS CALL
				// m.Realm.DidUpdate(m, arg0Base, nil, nil) FIRST TO CHECK WRITE PERMISSIONS.
				switch arg1Value := arg1.TV.V.(type) {
				// ------------------------------------------------------------
				// append(*SliceValue, nil)
				case nil: // no change
					m.PushValue(TypedValue{
						T: arg0Type,
						V: arg0Value,
					})
					return

				// ------------------------------------------------------------
				// append(*SliceValue, *SliceValue)
				case *SliceValue:
					arg1Length := arg1Value.Length
					arg1Offset := arg1Value.Offset
					arg1Base := arg1Value.GetBase(m.Store)
					if arg0Length+arg1Length <= arg0Capacity {
						// append(*SliceValue, *SliceValue) w/i capacity -----
						if 0 < arg1Length { // implies 0 < xvc
							// DEFENSIVE: in this case, we're writing data directly
							// into the backing array of arg0. Ensure we can write
							// to it.
							if m.IsReadonly(arg0.TV) {
								m.Panic(typedString("cannot append to readonly tainted slice"))
							}

							if arg0Base.Data == nil {
								// append(*SliceValue.List, *SliceValue) ---------
								// The list-source sub-branch marks arg0Base dirty via
								// per-element DidUpdate; the data-source sub-branch must
								// call DidUpdate itself, because copyDataToList writes raw
								// bytes into arg0Base.List without going through Assign2.
								list := arg0Base.List
								if arg1Base.Data == nil {
									m.incrCPU(OpCPUSlopeCopyElement * int64(arg1Length))
									dstStart := arg0Offset + arg0Length
									srcStart := arg1Offset
									srcEnd := arg1Offset + arg1Length

									step := 1
									start := 0
									end := arg1Length
									// Overlap-safe copy: copy backward when dst starts after src to avoid clobbering.
									requiresBackwardCopy := arg0Base == arg1Base && dstStart > srcStart && dstStart < srcEnd
									if requiresBackwardCopy {
										step = -1
										start = arg1Length - 1
										end = -1
									}
									for i := start; i != end; i += step {
										oldElem := list[dstStart+i]
										newElem := arg1Base.List[arg1Offset+i].Copy(m.Alloc, m.Store)
										list[dstStart+i] = newElem

										m.Realm.DidUpdate(m,
											arg0Base,
											oldElem.GetFirstObject(m.Store),
											newElem.GetFirstObject(m.Store),
										)
									}
								} else {
									// Mark arg0Base dirty before the raw copyDataToList
									// write (see the branch comment above).
									m.Realm.DidUpdate(m, arg0Base, nil, nil)
									m.incrCPU(OpCPUSlopeCopyPrimitive * int64(arg1Length))
									copyDataToList(
										list[arg0Offset+arg0Length:arg0Offset+arg0Length+arg1Length],
										arg1Base.Data[arg1Offset:arg1Offset+arg1Length],
										arg0Type.Elem())
								}
							} else {
								// append(*SliceValue.Data, *SliceValue) ---------
								// DidUpdate is required here: raw byte copies do not
								// go through Assign2, so arg0Base would not be marked
								// dirty otherwise.
								m.Realm.DidUpdate(m, arg0Base, nil, nil)
								data := arg0Base.Data
								if arg1Base.Data == nil {
									m.incrCPU(OpCPUSlopeCopyPrimitive * int64(arg1Length))
									copyListToData(
										data[arg0Offset+arg0Length:arg0Offset+arg0Length+arg1Length],
										arg1Base.List[arg1Offset:arg1Offset+arg1Length])
								} else {
									m.incrCPU(OpCPUSlopeCopyPrimitive * int64(arg1Length))
									copy(
										data[arg0Offset+arg0Length:arg0Offset+arg0Length+arg1Length],
										arg1Base.Data[arg1Offset:arg1Offset+arg1Length])
								}
							}
							m.PushValue(TypedValue{
								T: arg0Type,
								V: m.Alloc.NewSlice(arg0Base, arg0Offset, arg0Length+arg1Length, arg0Capacity),
							})
							return
						} else { // no change
							m.PushValue(TypedValue{
								T: arg0Type,
								V: arg0Value,
							})
							return
						}
					} else if arg0Type.Elem().Kind() == Uint8Kind {
						// append(*SliceValue, *SliceValue) new data bytes ---
						newLength := arg0Length + arg1Length
						arrayValue := m.Alloc.NewDataArray(nil, newLength)
						if 0 < arg0Length {
							m.incrCPU(OpCPUSlopeCopyPrimitive * int64(arg0Length))
							if arg0Base.Data == nil {
								copyListToData(
									arrayValue.Data[:arg0Length],
									arg0Base.List[arg0Offset:arg0Offset+arg0Length])
							} else {
								copy(
									arrayValue.Data[:arg0Length],
									arg0Base.Data[arg0Offset:arg0Offset+arg0Length])
							}
						}
						if 0 < arg1Length {
							m.incrCPU(OpCPUSlopeCopyPrimitive * int64(arg1Length))
							if arg1Base.Data == nil {
								copyListToData(
									arrayValue.Data[arg0Length:newLength],
									arg1Base.List[arg1Offset:arg1Offset+arg1Length])
							} else {
								copy(
									arrayValue.Data[arg0Length:newLength],
									arg1Base.Data[arg1Offset:arg1Offset+arg1Length])
							}
						}
						m.pushNewSlice(arg0Type, arrayValue, newLength, newLength)
						return
					} else {
						// append(*SliceValue, *SliceValue) new list ---------
						arrayLen := arg0Length + arg1Length
						arrayValue := m.Alloc.NewListArray(nil, arrayLen)
						// Anchored through the copies, as above.
						m.Alloc.PushAnchor(arrayValue.List)
						if arg0Length > 0 {
							if arg0Base.Data == nil {
								m.incrCPU(OpCPUSlopeCopyElement * int64(arg0Length))
								for i := range arg0Length {
									arrayValue.List[i] = arg0Base.List[arg0Offset+i].Copy(m.Alloc, m.Store)
								}
							} else {
								panic("should not happen")
							}
						}

						if arg1Length > 0 {
							if arg1Base.Data == nil {
								m.incrCPU(OpCPUSlopeCopyElement * int64(arg1Length))
								for i := range arg1Length {
									arrayValue.List[arg0Length+i] = arg1Base.List[arg1Offset+i].Copy(m.Alloc, m.Store)
								}
							} else {
								m.incrCPU(OpCPUSlopeCopyPrimitive * int64(arg1Length))
								copyDataToList(
									arrayValue.List[arg0Length:arg0Length+arg1Length],
									arg1Base.Data[arg1Offset:arg1Offset+arg1Length],
									arg1Type.Elem(),
								)
							}
						}
						m.Alloc.PopAnchor()
						m.pushNewSlice(arg0Type, arrayValue, arrayLen, arrayLen)
						return
					}
				// ------------------------------------------------------------
				default:
					panic("should not happen")
				}
			// ----------------------------------------------------------------
			// append(?!!, ???)
			default:
				panic("should not happen")
			}
		},
	)
	defNative("cap",
		Flds( // params
			"x", AnyT(),
		),
		Flds( // results
			"", "int",
		),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(m.Store)
			res0 := TypedValue{
				T: IntType,
				V: nil,
			}
			res0.SetInt(int64(arg0.TV.GetCapacity()))
			m.PushValue(res0)
		},
	)
	defNative("copy",
		Flds( // params
			"dst", GenT("X", nil),
			"src", GenT("Y", nil),
		),
		Flds( // results
			"", "int",
		),
		func(m *Machine) {
			arg0, arg1 := m.LastBlock().GetParams2(m.Store)
			dst, src := arg0, arg1
			bdt := baseOf(dst.TV.T).(*SliceType)
			switch bst := baseOf(src.TV.T).(type) {
			case PrimitiveType:
				if debug {
					debug.Println("copy(<%s>,<%s>)", bdt.String(), bst.String())
				}
				if bst.Kind() != StringKind {
					panic("should not happen")
				}
				if bdt.Elt != Uint8Type {
					panic("should not happen")
				}
				// NOTE: this implementation is almost identical to the next one.
				dstl := dst.TV.GetLength()
				srcl := src.TV.GetLength()
				minl := min(srcl, dstl)
				if minl == 0 {
					// return 0.
					m.PushValue(defaultTypedValue(m.Alloc, IntType))
					return
				}
				dstv := dst.TV.V.(*SliceValue)
				if m.IsReadonly(dst.TV) {
					m.Panic(typedString("cannot copy to readonly tainted slice"))
				}
				dstBase := dstv.GetBase(m.Store)
				// The fast path below writes raw bytes straight into
				// dstBase.Data, bypassing Assign2 — so this top-level DidUpdate
				// is what marks the backing array dirty and enforces cross-realm
				// write permissions (mirroring append). In the slow per-element
				// path Assign2's DataByteType branch also calls DidUpdate, making
				// this redundant but harmless there.
				m.Realm.DidUpdate(m, dstBase, nil, nil)
				// PointerValue.Assign2 fast-paths DataByteType: just SetDataByte
				// + single DidUpdate. Per-byte cost lands in the Primitive tier.
				m.incrCPU(OpCPUSlopeCopyPrimitive * int64(minl))
				if dstBase.Data != nil {
					// Copy string bytes directly into the Data-backed
					// destination, instead of materializing a heap-allocated
					// pointer box per element (see GetElementPointer).
					copy(dstBase.Data[dstv.Offset:dstv.Offset+minl], src.TV.GetString())
				} else {
					for i := range minl {
						dstev := dstv.GetElementPointer(m.Store, i, bdt.Elt)
						srcev := src.TV.GetPointerAtIndexInt(m.Store, i)
						dstev.Assign2(m, m.Alloc, m.Store, m.Realm, srcev.Deref(m.Store), false)
					}
				}
				res0 := TypedValue{
					T: IntType,
					V: nil,
				}
				res0.SetInt(int64(minl))
				m.PushValue(res0)
				return
			case *SliceType:
				dstl := dst.TV.GetLength()
				srcl := src.TV.GetLength()
				minl := min(srcl, dstl)
				if minl == 0 {
					// return 0.
					m.PushValue(defaultTypedValue(m.Alloc, IntType))
					return
				}
				dstv := dst.TV.V.(*SliceValue)
				if m.IsReadonly(dst.TV) {
					m.Panic(typedString("cannot copy to readonly tainted slice"))
				}
				dstBase := dstv.GetBase(m.Store)
				// Same as above: the Data-backed fast path bypasses Assign2, so
				// this top-level DidUpdate marks the array dirty and enforces
				// cross-realm write permissions.
				m.Realm.DidUpdate(m, dstBase, nil, nil)
				srcv := src.TV.V.(*SliceValue)
				srcBase := srcv.GetBase(m.Store)
				dstStart := dstv.Offset
				srcStart := srcv.Offset
				srcEnd := srcStart + minl

				m.incrCPU(OpCPUSlopeCopyElement * int64(minl))
				if dstBase.Data != nil && srcBase.Data != nil {
					// Copy bytes directly between Data-backed slices, instead
					// of materializing two heap-allocated pointer boxes per
					// element (see GetElementPointer). Go's copy is
					// overlap-safe in both directions.
					copy(dstBase.Data[dstStart:dstStart+minl], srcBase.Data[srcStart:srcEnd])
				} else {
					step := 1
					start := 0
					end := minl
					// Overlap-safe copy: copy backward when dst starts after src to avoid clobbering.
					requiresBackwardCopy := dstBase == srcBase && dstStart > srcStart && dstStart < srcEnd
					if requiresBackwardCopy {
						step = -1
						start = minl - 1
						end = -1
					}
					for i := start; i != end; i += step {
						dstev := dstv.GetElementPointer(m.Store, i, bdt.Elt)
						srcev := srcv.GetElementPointer(m.Store, i, bst.Elt)
						dstev.Assign2(m, m.Alloc, m.Store, m.Realm, srcev.Deref(m.Store), false)
					}
				}
				res0 := TypedValue{
					T: IntType,
					V: nil,
				}
				res0.SetInt(int64(minl))
				m.PushValue(res0)
				return
			default:
				panic("should not happen")
			}
		},
	)
	defNative("delete",
		Flds( // params
			"m", MapT(GenT("K", nil), GenT("V", nil)), // map type
			"k", GenT("K", nil), // map key
		),
		nil, // results
		func(m *Machine) {
			arg0, arg1 := m.LastBlock().GetParams2(m.Store)
			itv := arg1.Deref(m.Store)
			switch baseOf(arg0.TV.T).(type) {
			case *MapType:
				if arg0.TV.V == nil {
					return // delete on nil map is a no-op, matching Go behavior.
				}
				mv := arg0.TV.V.(*MapValue)

				if m.IsReadonly(arg0.TV) {
					m.Panic(typedString("cannot delete from readonly tainted map"))
				}

				val, ok := mv.GetValueForKey(m.GasMeter, m.Store, &itv)
				if !ok {
					return
				}
				// delete; capture the STORED key that was removed. Detaching
				// the argument key (itv) instead orphaned the stored key object
				// in the store — it was never DecRef'd nor marked deleted.
				delKey := mv.DeleteForKey(m.GasMeter, m.Store, &itv)

				// mark the STORED key object as deleted (not the argument key)
				if delKey != nil {
					m.Realm.DidUpdate(m, mv, delKey.GetFirstObject(m.Store), nil)
				}

				// mark value as deleted
				valObj := val.GetFirstObject(m.Store)
				m.Realm.DidUpdate(m, mv, valObj, nil)

				return
			default:
				panic(fmt.Sprintf(
					"unexpected map type %s",
					arg0.TV.T.String()))
			}
		},
	)
	defNative("len",
		Flds( // params
			"x", AnyT(),
		),
		Flds( // results
			"", "int",
		),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(m.Store)
			res0 := TypedValue{
				T: IntType,
				V: nil,
			}
			res0.SetInt(int64(arg0.TV.GetLength()))
			m.PushValue(res0)
		},
	)
	// NOTE: The variadic signature is intentionally permissive.
	// Actual argument count validation (e.g. slices require 2-3 args,
	// maps/channels require 1-2) is enforced at preprocess time in
	// the "make" special case of CallExpr, not here.
	defNative("make",
		Flds( // params
			"t", GenT("T.(type)", nil),
			"z", Vrd(AnyT()),
		),
		Flds( // results
			"", GenT("T", nil),
		),
		func(m *Machine) {
			arg0, arg1 := m.LastBlock().GetParams2(m.Store)
			vargs := arg1
			vargsl := vargs.TV.GetLength()
			tt := arg0.TV.GetType()
			m.Alloc.checkConstructionTime(tt)
			switch bt := baseOf(tt).(type) {
			case *SliceType:
				et := bt.Elem()
				switch vargsl {
				case 1:
					lv := vargs.TV.GetPointerAtIndexInt(m.Store, 0).Deref(m.Store)
					li := int(lv.ConvertGetInt())
					if li < 0 {
						m.Panic(typedRuntimeError("runtime error: makeslice: len out of range"))
					}
					if et.Kind() == Uint8Kind {
						arrayValue := m.Alloc.NewDataArray(nil, li)
						m.pushNewSlice(tt, arrayValue, li, li)
						return
					} else {
						arrayValue := m.Alloc.NewListArray(nil, li)
						// init zero elements with concrete type. The list
						// is a Go local until pushed, so anchor it through
						// the fill. See Allocator.anchors.
						m.Alloc.PushAnchor(arrayValue.List)
						fillDefaultList(m.Alloc, arrayValue.List, et, PkgID{})
						m.Alloc.PopAnchor()
						m.pushNewSlice(tt, arrayValue, li, li)
						return
					}
				case 2:
					lv := vargs.TV.GetPointerAtIndexInt(m.Store, 0).Deref(m.Store)
					li := int(lv.ConvertGetInt())
					cv := vargs.TV.GetPointerAtIndexInt(m.Store, 1).Deref(m.Store)
					ci := int(cv.ConvertGetInt())

					if li < 0 {
						m.Panic(typedRuntimeError("runtime error: makeslice: len out of range"))
					}
					if ci < 0 {
						m.Panic(typedRuntimeError("runtime error: makeslice: cap out of range"))
					}
					if ci < li {
						m.Panic(typedRuntimeError("runtime error: makeslice: cap out of range"))
					}

					if et.Kind() == Uint8Kind {
						arrayValue := m.Alloc.NewDataArray(nil, ci)
						m.pushNewSlice(tt, arrayValue, li, ci)
						return
					} else {
						arrayValue := m.Alloc.NewListArray(nil, ci)
						// Initialize all elements within capacity with default
						// type values. These need to be initialized because future
						// slice operations could get messy otherwise. Simple capacity
						// expansions like `a = a[:cap(a)]` would make it trivial to
						// initialize zero values at the time of the slice operation.
						// But sequences of operations like:
						// 		a := make([]int, 1, 10)
						// 		a = a[7:cap(a)]
						// 		a = a[3:5]
						//
						// require a bit more work to handle correctly, requiring that
						// all new TypedValue slice elements be checked to ensure they have
						// a value for every slice operation, which is not desirable.
						// Anchored as in the case above.
						m.Alloc.PushAnchor(arrayValue.List)
						fillDefaultList(m.Alloc, arrayValue.List, et, PkgID{})
						m.Alloc.PopAnchor()
						m.pushNewSlice(tt, arrayValue, li, ci)
						return
					}
				default:
					panic("make() of slice type takes 2 or 3 arguments")
				}
			case *MapType:
				switch vargsl {
				case 0, 1:
					// The optional size argument is an advisory hint.
					// GnoVM ignores it: the map is created empty and
					// grows on insertion, with each item charged then
					// (via AllocateMapItem).
					//
					// This diverges from Go, which preallocates buckets
					// sized to the hint (Go only forces a 0 hint when it
					// is negative or large enough to overflow its size
					// math). GnoVM skips that on purpose: the hint is not
					// persisted across state recovery, and honoring it
					// would either double-charge gas for the items or let
					// a large hint trigger an unmetered Go-level
					// preallocation. As in Go, no hint value ever panics.
					m.PushValue(TypedValue{
						T: tt,
						V: m.Alloc.NewMap(tt),
					})
					return
				default:
					panic("make() of map type takes 1 or 2 arguments")
				}
			default:
				panic(fmt.Sprintf(
					"cannot make type %s kind %v",
					tt.String(), tt.Kind()))
			}
		},
	)
	// new(T) allocates a fresh *HeapItemValue per call, including for
	// zero-sized T, so each result is a distinct pointer. See
	// PointerValue (values.go).
	defNative("new",
		Flds( // params
			"t", GenT("T.(type)", nil),
		),
		Flds( // results
			"", GenT("*T", nil),
		),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(m.Store)
			tt := arg0.TV.GetType()
			m.Alloc.checkConstructionTime(tt)
			tv := defaultTypedValue(m.Alloc, tt)
			// tv is a Go local until pushed, and the heap item and the
			// pointer type below allocate, so anchor it until then. See
			// Allocator.anchors.
			m.Alloc.PushAnchor([]TypedValue{tv})
			m.Alloc.AllocatePointer()
			hi := m.Alloc.NewHeapItem(tt, tv)
			pt := m.Alloc.NewType(&PointerType{
				Elt: tt,
			})
			m.Alloc.PopAnchor()
			m.PushValue(TypedValue{
				T: pt,
				V: PointerValue{
					TV:    &hi.Value,
					Base:  hi,
					Index: 0,
				},
			})
		},
	)

	// NOTE: panic is its own statement type, and is not defined as a function.
	defNative("print",
		Flds( // params
			"xs", Vrd(AnyT()), // args[0]
		),
		nil, // results
		func(m *Machine) {
			if bm.NativeEnabled {
				arg0 := m.LastBlock().GetParams1(m.Store)
				ncode := benchNativePrintCode(m, arg0)
				old := bm.StartNative(ncode)
				prevOutput := m.Output
				m.Output = io.Discard
				defer func() {
					bm.StopNative(ncode, old)
					m.Output = prevOutput
				}()
			}

			arg0 := m.LastBlock().GetParams1(m.Store)
			uversePrint(m, arg0, false)
		},
	)
	defNative("println",
		Flds( // param
			"xs", Vrd(AnyT()), // args[0]
		),
		nil, // results
		func(m *Machine) {
			if bm.NativeEnabled {
				arg0 := m.LastBlock().GetParams1(m.Store)
				ncode := benchNativePrintCode(m, arg0)
				old := bm.StartNative(ncode)
				prevOutput := m.Output
				m.Output = io.Discard
				defer func() {
					bm.StopNative(ncode, old)
					m.Output = prevOutput
				}()
			}
			arg0 := m.LastBlock().GetParams1(m.Store)
			uversePrint(m, arg0, true)
		},
	)
	defNative("panic",
		Flds( // params
			"exception", AnyT(),
		),
		nil, // results
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(m.Store)
			ex := arg0.TV.Copy(m.Alloc, m.Store)
			// m.Panic(ex) also works, but after return will immediately OpPanic2.
			// This should be the only place .pushPanic() is called
			// outside of op_*.go doOp*() functions.
			m.pushPanic(ex)
		},
	)
	defNative("recover",
		nil, // params
		Flds( // results
			"exception", AnyT(),
		),
		func(m *Machine) {
			exception := m.Recover()
			if exception == nil {
				m.PushValue(TypedValue{})
			} else {
				m.PushValue(exception.Value)
			}
		},
	)

	//----------------------------------------
	// Gno2 types
	def("address", asValue(gAddressType))
	defNativeMethod("address", "String",
		nil, // params
		Flds( // results
			"", "string",
		),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(nil)
			res0 := typedString(arg0.TV.GetString())
			m.PushValue(res0)
		},
	)
	defNativeMethod("address", "IsValid",
		nil, // params
		Flds( // results
			"", "bool",
		),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(nil)
			b32addr := arg0.TV.GetString()
			addr, err := crypto.AddressFromBech32(b32addr)
			if err != nil {
				m.PushValue(typedBool(false))
				return
			}
			_ = addr
			m.PushValue(typedBool(len(addr) == 20))
		},
	)
	def("realm", asValue(gRealmType))
	def(".grealm", asValue(gConcreteRealmType))
	defNativePtrMethod(".grealm", "Address",
		nil, // params
		Flds( // results
			"", "address",
		),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(nil)
			sv := derefRealmStruct(m.Store, arg0.TV)
			addr := sv.Fields[0].GetString()
			m.PushValue(TypedValue{T: gAddressType, V: StringValue(addr)})
		},
	)
	defNativePtrMethod(".grealm", "PkgPath",
		nil, // params
		Flds( // results
			"", "string",
		),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(nil)
			sv := derefRealmStruct(m.Store, arg0.TV)
			path := sv.Fields[1].GetString()
			m.PushValue(typedString(path))
		},
	)
	defNativePtrMethod(".grealm", "Previous",
		nil, // params
		Flds( // results
			"", "realm",
		),
		func(m *Machine) {
			// Return the prev field verbatim when it carries a realm
			// value (non-nil prev); installCrossingCur stored it detached.
			// At the chain root or after a testing.SetRealm UserRealm
			// override, the prev field is a truly-nil TypedValue — in
			// that case panic to match runtime.PreviousRealm()'s walk-end
			// behavior, so user code has a consistent boundary signal
			// across both APIs and can use defer-recover if it needs to
			// detect the EOA root.
			arg0 := m.LastBlock().GetParams1(nil)
			sv := derefRealmStruct(m.Store, arg0.TV)
			prev := sv.Fields[2]
			if prev.T == nil { // truly-nil — no previous beyond this.
				m.PanicString("frame not found: cannot seek beyond origin caller override")
				return
			}
			m.PushValue(prev)
		},
	)
	// IsCode / IsUser / IsUserCall / IsUserRun / IsEphemeral mirror the
	// classification methods on chain/runtime.Realm so a captured `cur`
	// can answer caller-shape questions without a runtime walk. The
	// derivations are pure on the (addr, pkgPath) stored in the .grealm
	// struct and match the chain/runtime implementations at
	// gnovm/stdlibs/chain/runtime/frame.gno.
	defNativePtrMethod(".grealm", "IsCode",
		nil,
		Flds("", "bool"),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(nil)
			sv := derefRealmStruct(m.Store, arg0.TV)
			m.PushValue(typedBool(sv.Fields[1].GetString() != ""))
		},
	)
	defNativePtrMethod(".grealm", "IsUserCall",
		nil,
		Flds("", "bool"),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(nil)
			sv := derefRealmStruct(m.Store, arg0.TV)
			m.PushValue(typedBool(sv.Fields[1].GetString() == ""))
		},
	)
	defNativePtrMethod(".grealm", "IsUserRun",
		nil,
		Flds("", "bool"),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(nil)
			sv := derefRealmStruct(m.Store, arg0.TV)
			addr := sv.Fields[0].GetString()
			path := sv.Fields[1].GetString()
			m.PushValue(typedBool(realmIsUserRun(addr, path)))
		},
	)
	defNativePtrMethod(".grealm", "IsUser",
		nil,
		Flds("", "bool"),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(nil)
			sv := derefRealmStruct(m.Store, arg0.TV)
			addr := sv.Fields[0].GetString()
			path := sv.Fields[1].GetString()
			m.PushValue(typedBool(path == "" || realmIsUserRun(addr, path)))
		},
	)
	defNativePtrMethod(".grealm", "IsEphemeral",
		nil,
		Flds("", "bool"),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(nil)
			sv := derefRealmStruct(m.Store, arg0.TV)
			m.PushValue(typedBool(realmIsEphemeral(sv.Fields[1].GetString())))
		},
	)
	// IsCurrent returns true iff the receiver is the captured cur of the
	// topmost crossing frame on the live call stack — i.e., the receiver
	// was minted by installCrossingCur for the currently-executing
	// crossing-function invocation, not derived from a .Previous() walk
	// nor obtained from a sibling/ancestor crossing frame.
	//
	// Comparison is pointer-identity on the underlying *HeapItemValue,
	// not (addr, pkgPath) equality: two distinct cross-calls into the
	// same realm (A→B→A re-entry, or A→B return → A again) mint distinct
	// .grealm HIVs, so IsCurrent returns true for at most one frame's
	// cur at any moment.
	//
	// Receivers reached only via the bare-struct value-receiver path (no
	// HIV wrapper) always return false, since pointer-identity comparison
	// has no anchor there. Returns false when no crossing frame is in
	// scope (top of machine during package init's non-crossing entry,
	// MsgRun main, etc.).
	defNativePtrMethod(".grealm", "IsCurrent",
		nil,
		Flds("", "bool"),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(nil)
			m.PushValue(typedBool(realmIsCurrentOnMachine(m, arg0.TV)))
		},
	)
	// Sub mints a sub-realm identity token: a realm value whose pkgpath
	// is the synthesized "host#subpath" ("#" is reserved — no real
	// package path can contain it, see ValidateMemPackageAny) and whose
	// address derives from that synthesized path. After
	// cross(cur.Sub(x)) downstream callees see the sub-identity through
	// the ordinary cur.Previous() idiom; the host is recoverable by
	// splitting the pkgpath on "#" (chain.SplitPkgSubPath).
	//
	// The sub-token's prev is the receiver's prev (the host is not
	// inserted as a chain step); the minting cur is held in the
	// internal parent field, which anchors IsCurrent/cross staleness
	// checks and is not exposed via Previous().
	//
	// The entry guard is strict pointer identity against the topmost
	// crossing frame's Cur — deliberately NOT the relaxed
	// realmIsCurrentOnMachine path — so sub-tokens (whose own HIV is
	// never a frame's Cur) can never be Sub'd. The caller-pkgpath check
	// (m.Realm.Path == host) forbids minting from a passed-around
	// foreign cur. Ephemeral (/e/) hosts cannot mint sub-identities.
	defNativePtrMethod(".grealm", "Sub",
		Flds( // params
			"subpath", "string",
		),
		Flds( // results
			"", "realm",
		),
		func(m *Machine) {
			arg0, arg1 := m.LastBlock().GetParams2(nil)
			recv := arg0.TV
			subpath := arg1.TV.GetString()
			sv := derefRealmStruct(m.Store, recv)
			host := sv.Fields[realmFieldPkgPath].GetString()
			synthesized := host + subRealmSep + subpath
			// Charge before any work (so failed calls pay too) with the
			// same Base+Slope·len calibration as chain.packageAddress —
			// the dominant cost is the identical bech32 derivation. Note
			// this is ON TOP of the flat OpCPUCallNativeBody that
			// chargeNativeGas already levies for every uverse native
			// (NativePkg == ""), so Sub is priced slightly above bare
			// packageAddress — a deliberate, safe overcharge covering the
			// extra validation/frame-walk/allocation Sub does. (A
			// native_gas.go table entry can't be used: the table is only
			// consulted for stdlib natives, not uverse ones.)
			m.incrCPU(OpCPUSubRealmBase + OpCPUSubRealmSlope*int64(len(synthesized))/1024)
			if err := subRealmPathError(host, subpath, synthesized); err != "" {
				m.PanicString(err)
				return
			}
			topHIV := topmostCrossingFrameCurHIV(m)
			if topHIV == nil {
				m.PanicString("Sub: no live crossing frame")
				return
			}
			recvHIV := realmHIV(recv)
			if recvHIV == nil || recvHIV != topHIV {
				m.PanicString("Sub: receiver is not the live cur (stale, sibling, or a sub-token)")
				return
			}
			if realmIsEphemeral(host) {
				m.PanicString("Sub: ephemeral realms cannot mint sub-identities")
				return
			}
			if m.Realm == nil || m.Realm.Path != host {
				m.PanicString("Sub: caller is not operating in the receiver's namespace")
				return
			}
			sub := newSubRealmHIVPointer(m.Alloc,
				string(DerivePkgBech32Addr(synthesized)),
				synthesized,
				sv.Fields[realmFieldPrev], // prev: the host is skipped, not a chain step
				subpath,
				TypedValue{T: gConcreteRealmPtrType, V: recv.V}, // parent anchor
			)
			m.PushValue(sub)
		},
	)
	// Subpath returns the sub-token's subpath, or "" for a primary cur.
	// Derived from the pkgPath field (the substring after the first
	// "#"), NOT the internal subpath field, so the answer stays
	// consistent with chain.SplitPkgSubPath for any realm value —
	// including test-built "#"-bearing values whose internal field is
	// empty. This is the canonical "am I a sub, and of what subpath"
	// accessor; consumers should prefer it over parsing PkgPath().
	defNativePtrMethod(".grealm", "Subpath",
		nil,
		Flds("", "string"),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(nil)
			sv := derefRealmStruct(m.Store, arg0.TV)
			path := sv.Fields[realmFieldPkgPath].GetString()
			_, sub, _ := strings.Cut(path, subRealmSep)
			m.PushValue(typedString(sub))
		},
	)
	defNativePtrMethod(".grealm", "String",
		nil, // params
		Flds( // results
			"", "string",
		),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(nil)
			sv := derefRealmStruct(m.Store, arg0.TV)
			addr := sv.Fields[0].GetString()
			path := sv.Fields[1].GetString()
			m.PushValue(typedString("realm{" + path + ":" + addr + "}"))
		},
	)
	// Seal marker; see gRealmType for rationale.
	defNativePtrMethod(".grealm", ".seal",
		nil, nil,
		func(m *Machine) {},
	)
	def(".cur", undefined)    // special keyword for non-cross-calling main(cur realm)
	def(".origin", undefined) // sentinel for compiler-synthesized chain-root crossing calls (MsgCall keeper synthesis)
	// cross(rlm) is the explicit cross-call form. It validates
	// IsCurrent on rlm and returns it unchanged.
	//
	// When used at Args[0] of a crossing call (the intended usage),
	// the validated rlm flows through to the outer call's Args[0]
	// slot; installCrossingCur peeks the realm value and uses it as
	// the new cur's prev. No second IsCurrent check is needed
	// downstream because cross has already validated.
	//
	// realmIsCurrentOnMachine skips cross's own frame (cross is a
	// non-crossing native), finds the most recent crossing frame —
	// the caller of whatever evaluated cross(rlm) — and compares
	// rlm's HIV against that frame's Cur by pointer identity. Catches
	// stale rlm from sibling frames or captured-and-outlived frames.
	//
	// The Go-side typechecker shim narrows X to realm via the
	// .gnobuiltins.gno signature `func cross(rlm realm) realm`.
	defNative("cross",
		Flds( // param
			"rlm", GenT("X", nil),
		),
		Flds( // result
			"result", GenT("X", nil),
		),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(nil)
			if !realmIsCurrentOnMachine(m, arg0.TV) {
				panic("cross: rlm is not the current cur (stale capture or sibling frame)")
			}
			m.PushValue(*arg0.TV)
		},
	)
	defNative("attach",
		Flds( // params
			"xs", Vrd(AnyT()), // args[0]
		),
		nil, // results
		func(m *Machine) {
			panic("attach() is not yet supported")
		},
	)
	// Typed nils in Go1 are problematic.
	// https://dave.cheney.net/2017/08/09/typed-nils-in-go-2
	// Dave Cheney suggests typed-nil == nil when the typed-nil is not an
	// interface type, but arguably it should be the other way around, e.g.
	// > (*int)(nil) != nil.
	// Since Gno doesn't yet support reflect, and since even with reflect
	// implementing istypednil() is annoying, while istypednil() shouldn't
	// require reflect, Gno should therefore offer istypednil() as a uverse
	// function.
	// XXX REMOVE, move to std function.
	defNative("istypednil",
		Flds( // params
			"x", AnyT(),
		),
		Flds( // results
			"", "bool",
		),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(m.Store)
			m.PushValue(typedBool(arg0.TV.IsTypedNil()))
		},
	)
	// In the final form, it will do nothing if no abort; but otherwise
	// will make it as if nothing happened (with full cache wrapping). This
	// gives programs precognition, or at least hypotheticals.
	// e.g. "If it **would have** done this, do that instead".
	//
	// XXX This is only enabled in testing mode (for now), and test
	// developers should be aware that behavior will change to be like
	// above; currently it doesn't cache-wrap the fn function so residual
	// state mutations remain even after revive(), but they will be
	// "magically" rolled back upon panic in the future. The fn function
	// must *always* panic in the end in order to prevent state mutations
	// after a non-aborting transaction.
	defNative("revive",
		Flds( // params
			"fn", FuncT(nil, nil),
		),
		Flds( // results
			"ex", AnyT(),
		),
		func(m *Machine) {
			arg0 := m.LastBlock().GetParams1(m.Store)
			if m.ReviveEnabled {
				last := m.LastFrame()

				// Push the no-abort result.
				// last.SetRevive() marks the frame and this
				// value will get replaced w/ exception.
				m.PushValue(TypedValue{})
				last.SetIsRevive()

				// Push function and precall it.
				m.PushExpr(Call(&ConstExpr{Source: X("fn"), TypedValue: *arg0.TV}))
				m.PushOp(OpPrecall)
				m.PushValue(*arg0.TV)
			} else {
				// If revive isn't enabled just panic.
				m.pushPanic(typedString("revive() not enabled"))
				// m.PushValue(TypedValue{})
			}
		},
	)
	uverseValue = uverseNode.NewPackage(nil)

	sealUverseTypes()
}

// sealUverseTypes pre-fills the lazily-memoized fields on the shared, process-
// global uverse type singletons, single-threaded during package init, so they
// are read-only afterward and the parallel test suites (and `gno test -p`) do
// not race filling them on first concurrent access.
//
// Each Type kind caches metadata on first use — TypeID (and, for interfaces,
// the in-place sort of the Methods slice that TypeID performs), FuncType.bound
// (and its own TypeID, returned by method lookups via BoundType), Declared/
// StructType.pkgID, Interface/StructType effective counts, StructType.comparable
// (filled at runtime via isEql) — none of which is safe to fill from multiple
// goroutines. Computing them here once makes the shared type graph immutable.
//
// Per-store types are affected too, which this comment used to deny: a
// defaultStore's cacheNodes map is shared by every store forked from it, and
// concurrent queries read those nodes. They are sealed on publication instead,
// by seal.go, whose walk this shares. Only the roots differ.
//
// The set of shared types is everything reachable from the uverse block — both
// the named types installed via def() (any, error, the primitives, address,
// realm, ...) and the signatures of the native builtins (whose parameter/result
// types include shared interfaces like `any`) — plus a few roots not bound to a
// name in the block (gConcreteRealmPtrType, gByteSliceType).
func sealUverseTypes() {
	s := newSealer()
	for _, t := range []Type{
		gErrorType, gStringerType, gAddressType, gRealmType,
		gConcreteRealmType, gConcreteRealmPtrType, gByteSliceType,
		gPackageType, gTypeType,
	} {
		s.sealType(t)
	}
	// Walk everything reachable from the uverse block: named types installed
	// via def() (TypeValue) and the native builtin signatures (*FuncValue),
	// whose parameter/result types include shared interfaces like `any`.
	for i := range uverseNode.Values {
		switch v := uverseNode.Values[i].V.(type) {
		case TypeValue:
			s.sealType(v.Type)
		case *FuncValue:
			s.sealType(v.GetType(nil))
		}
	}
}

func copyDataToList(dst []TypedValue, data []byte, et Type) {
	for i := range data {
		dst[i] = TypedValue{T: et}
		dst[i].SetUint8(data[i])
	}
}

func copyListToData(dst []byte, tvs []TypedValue) {
	for i := range tvs {
		dst[i] = tvs[i].GetUint8()
	}
}

// runesStringLen returns the length of string(runes) for the runes in tvs.
func runesStringLen(tvs []TypedValue) int {
	size := 0
	for i := range tvs {
		n := utf8.RuneLen(tvs[i].GetInt32())
		if n < 0 {
			n = utf8.RuneLen(utf8.RuneError)
		}
		size += n
	}
	return size
}

// listToString builds the size-byte string of the bytes, or runes, in tvs.
func listToString(tvs []TypedValue, size int, runes bool) string {
	var b strings.Builder
	b.Grow(size)
	if !runes {
		for i := range tvs {
			b.WriteByte(tvs[i].GetUint8())
		}
		return b.String()
	}
	var buf [256]byte
	n := 0
	for i := range tvs {
		if n > len(buf)-utf8.UTFMax {
			b.Write(buf[:n])
			n = 0
		}
		n += utf8.EncodeRune(buf[n:], tvs[i].GetInt32())
	}
	b.Write(buf[:n])
	return b.String()
}

func consumeGas(m *Machine, amount types.Gas) {
	if m.GasMeter != nil {
		m.GasMeter.ConsumeGas(amount, "CPUCycles")
	}
}

// uversePrint is used for the print and println functions.
// println passes newline = true.
// xv contains the variadic argument passed to the function.
//
// Output streams into a buffered meteredWriter, which charges gas via
// streamOutputGas once per flushed buffer rather than once per write. The
// cumulative output cost is therefore bounded by the per-tx gas budget,
// in proportion to the bytes produced, instead of being a single
// after-the-fact charge on the joined Go string.
//
// formatUverseOutput is preserved because the benchmark-only length sample
// (benchNativePrintCode, under bm.NativeEnabled) still uses it.
func uversePrint(m *Machine, xv PointerValue, newline bool) {
	consumeGas(m, NativeCPUUversePrintInit)
	mw := newMeteredWriter(m.Output, m)
	defer mw.Release()
	defer mw.Flush() // LIFO: runs before Release, after the loop (normal or panic).
	xvl := xv.TV.GetLength()
	for i := range xvl {
		if newline && i != 0 { // only println separates operands
			mw.WriteByte(' ')
		}
		ev := xv.TV.GetPointerAtIndexInt(m.Store, i).Deref(m.Store)
		ev.Fprint(mw, m)
	}
	if newline {
		mw.WriteByte('\n')
	}
}

// benchNativePrintCode samples the printed length to choose a native-print
// benchmark bucket WITHOUT charging gas. formatUverseOutput re-renders the
// args (and for Stringer/Error values re-runs their gno method via m.Eval),
// which would otherwise double-count the output gas uversePrint already
// charges. Both settable meters are nilled for the sample and restored.
//
// Caveat: store I/O gas charged inside an m.Eval'd Stringer/Error method
// cannot be suppressed here (the store's gas meter has no setter), so such a
// sample still leaks store gas into the bench measurement. This whole path is
// build-tag-gated (bm.NativeEnabled) instrumentation and never runs in
// consensus, so the residual is a calibration nuance, not a correctness issue.
func benchNativePrintCode(m *Machine, arg0 PointerValue) bm.NativeOp {
	gm, am := m.GasMeter, m.Alloc.GetGasMeter()
	m.GasMeter = nil
	m.Alloc.SetGasMeter(nil)
	defer func() {
		m.GasMeter = gm
		m.Alloc.SetGasMeter(am)
	}()
	return bm.GetNativePrintCode(len(formatUverseOutput(m, arg0, false)))
}

func formatUverseOutput(m *Machine, xv PointerValue, newline bool) []byte {
	xvl := xv.TV.GetLength()
	switch xvl {
	case 0:
		if newline {
			return bNewline
		}
	case 1:
		ev := xv.TV.GetPointerAtIndexInt(m.Store, 0).Deref(m.Store)
		res := ev.Sprint(m)
		if newline {
			res += "\n"
		}
		return []byte(res)
	default:
		var buf bytes.Buffer

		for i := range xvl {
			if newline && i != 0 { // only println separates operands
				buf.WriteByte(' ')
			}
			ev := xv.TV.GetPointerAtIndexInt(m.Store, i).Deref(m.Store)
			res := ev.Sprint(m)
			buf.WriteString(res)
		}
		if newline {
			buf.WriteByte('\n')
		}
		return buf.Bytes()
	}

	return nil
}

var bNewline = []byte("\n")
