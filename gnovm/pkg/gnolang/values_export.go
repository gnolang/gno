package gnolang

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"unicode/utf8"
)

// ErrExportSizeExceeded is returned by ExportValues / ExportObject when the
// estimated serialized size of the value tree exceeds the caller's budget.
// The chain's value-returning query endpoints surface this to the client
// instead of walking and then serializing a multi-gigabyte structure; see
// gno.land/adr/acd01fa29_query_export_size_guard.md.
var ErrExportSizeExceeded = errors.New("export size limit exceeded")

// ErrExportDepthExceeded is returned by ExportValues / ExportObject when the
// value tree nests deeper than maxExportDepth. It complements the size guard: a
// thin, deeply nested graph stays cheap per node, so tens of thousands of levels
// fit under the byte budget while the walk recurses toward a fatal stack
// overflow and amino.MarshalJSON runs superlinearly. See maxExportDepth and
// gno.land/adr/acd01fa29_query_export_size_guard.md.
var ErrExportDepthExceeded = errors.New("export depth limit exceeded")

// exportNodeEst is charged once per exported value/type node to account for
// amino's per-node JSON overhead (braces, field names, commas, the T/V/N
// envelope of a TypedValue). It is a deliberately rough estimate: the guard's
// job is to hard-cap the export walk's output, not to predict the exact JSON
// size.
//
// Every variable-length string the walk *emits* must be charged on top of this,
// at its own length: not just value content (StringValue, []byte Data) but also
// the node-attached names the walk copies out of types — field names, struct
// tags, pkg paths, type IDs. Those are caller-controlled (a deployed package
// may declare a struct tag of arbitrary length) and, for a non-declared struct
// type, are re-emitted once per element of a slice of that type. Charging only
// per node there made the effective bound nodeCount × maxTagLen: measured, a
// 10KB tag on an anonymous struct passed a 10MB budget while marshaling to
// 198MB. See TestExportValuesLimit_FieldNamesAndTagsCharged.
const exportNodeEst = 32

// maxExportDepth bounds the nesting depth of an export walk: the levels of
// *value* nesting it descends into (struct field, array/slice element, map
// key/value, block value, heap-item value). Peer-level object references do not
// count; see exportValue for which those are and why they are safe.
//
// This counts internal levels, not source-level ones, and the ratio between the
// two is shape-dependent, so the effective user-visible depth is a range, not a
// single number:
//
//   - a pointer-linked structure costs two internal levels per user level (the
//     struct field, then the heap item behind the pointer), so 1000 admits a
//     linked list of 500 nodes;
//   - a slice- or map-nested structure ([]interface{}{[]interface{}{...}},
//     map[string]interface{}) costs one, so 1000 admits 1000 levels.
//
// TestExportValuesLimit_EffectiveUserDepth pins both ends. Quote the 1000-level
// end when reasoning about cost: it is the shape that buys the most depth per
// byte charged, and therefore the one that sets the worst case (see the ADR's
// "Residual" section).
//
// The cap is set by the marshal cost, not the stack (which survives ~50k levels
// before the byte guard trips, at ~500MB of goroutine stack): amino.MarshalJSON
// is superlinear in depth, ~0.5s for a single chain at depth 1000 and ~66s at
// 10000. 1000 keeps a single chain sub-second on every shape measured (173ms
// pointer-linked at 500 nodes, 308ms slice-nested and 186ms map-nested at 1000
// levels) while staying far above any legitimate query result — persisted
// objects collapse to RefValue at depth 1, so only ephemeral structures built
// within one query nest here, and those are shallow (an AVL tree of millions of
// entries is ~depth 40).
//
// Depth alone does not bound total marshal cost, which is ~depth × output size;
// bounding that further is the byte budget's job. See the ADR's "Residual"
// section for the measurements.
const maxExportDepth = 1000

// exportLimiter bounds the estimated serialized size of an export walk. It is
// threaded through the walk and charged at every visited node; when the running
// estimate exceeds max it panics with ErrExportSizeExceeded, aborting the walk
// early — before the copy completes and before amino marshals anything. The
// entry points (ExportValues / ExportObject) recover the panic into a clean
// error.
//
// A nil *exportLimiter imposes no bound, which is what maxBytes <= 0 selects.
type exportLimiter struct {
	size     int64
	max      int64
	depth    int
	maxDepth int
}

// add charges n estimated bytes and panics with ErrExportSizeExceeded once the
// running total exceeds the budget. Nil-safe: a nil limiter charges nothing.
func (l *exportLimiter) add(n int64) {
	if l == nil {
		return
	}
	l.size += n
	if l.size > l.max {
		panic(ErrExportSizeExceeded)
	}
}

func (l *exportLimiter) addString(s string) {
	if l != nil {
		l.add(jsonStringLen(s))
	}
}

func exportRefNode(bn BlockNode, lim *exportLimiter) RefNode {
	ref := toRefNode(bn)
	// Beyond its two strings, a RefNode emits its type tag, its field names
	// and the span's five numbers: 158 bytes with single-digit positions.
	lim.add(6 * exportNodeEst)
	lim.addString(ref.Location.PkgPath)
	lim.addString(ref.Location.File)
	return ref
}

func jsonStringLen(s string) int64 {
	n := int64(2)
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			switch {
			case b == '"', b == '\\', b == '\b', b == '\f', b == '\n', b == '\r', b == '\t':
				n += 2
			case b < 0x20, b == '<', b == '>', b == '&':
				n += 6
			default:
				n++
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if (r == utf8.RuneError && size == 1) || r == '\u2028' || r == '\u2029' {
			n += 6
		} else {
			n += int64(size)
		}
		i += size
	}
	return n
}

// enter descends one level of value nesting, panicking with
// ErrExportDepthExceeded once the walk nests past maxDepth. Every nested value
// is entered through exportValue, so keeping the counter here makes the check
// and the increment the same act — a new value kind cannot forget to count
// itself. Must be paired with leave. Nil-safe: a nil limiter (unbounded,
// trusted input) imposes no depth bound, matching add().
func (l *exportLimiter) enter() {
	if l == nil {
		return
	}
	if l.depth > l.maxDepth {
		panic(ErrExportDepthExceeded)
	}
	l.depth++
}

// leave undoes one enter. Nil-safe, like enter.
func (l *exportLimiter) leave() {
	if l != nil {
		l.depth--
	}
}

// ExportRefValue represents a back-reference to an ephemeral Object already
// emitted earlier in the export stream. Unlike RefValue (which uses an
// ObjectID for persisted objects), ExportRefValue uses a synthetic ":N" ID,
// where N is an incrementing counter assigned in the encoder's DFS traversal
// order. The first time an ephemeral Object is visited it is expanded inline
// and assigned N = (count of previous inline expansions) + 1; any subsequent
// visit to the same Object emits ExportRefValue{":N"} instead of re-expanding
// it. The exception is an array or struct held by value (the V of an element,
// field or slot) that was first expanded that way too: ArrayValue.Copy may
// share it between copies, which are distinct Go values, so it is expanded
// again, counting as a new inline expansion. That sharing cannot form a
// cycle (see gnovm/adr/pr5814_iface_array_share.md). An object first emitted
// as a pointer or slice base keeps its back-references, which record aliasing.
//
// Consumers that need to resolve ":N" back to its inline occurrence must walk
// the exported tree in the same DFS order the encoder uses (source-order
// fields, slice/array indices, MapList insertion order, Block values), count
// each inline ephemeral Object as they encounter it, and look up the Nth one.
// Registered with Amino as "/gno.ExportRefValue".
type ExportRefValue struct {
	ObjectID string `json:"ObjectID"` // ":1", ":2", etc.
}

// exportSeen numbers the ephemeral Objects an export walk expands inline, in
// walk order, for ExportRefValue.
type exportSeen struct {
	ids map[Object]exportID
	n   int // inline expansions so far
}

type exportID struct {
	n       int  // the Object's first inline expansion
	byValue bool // first expanded as an array or struct held by value
}

func newExportSeen() *exportSeen {
	return &exportSeen{ids: make(map[Object]exportID)}
}

// expand numbers an inline expansion of oo and emits it. Back-references
// keep naming oo's first expansion, as ADR-002 specifies.
func (s *exportSeen) expand(oo Object, byValue bool, lim *exportLimiter) Value {
	s.n++
	if _, again := s.ids[oo]; !again {
		s.ids[oo] = exportID{n: s.n, byValue: byValue}
	}
	return exportCopyValue(oo, s, lim)
}

func (ExportRefValue) assertValue() {}
func (erv ExportRefValue) String() string {
	return fmt.Sprintf("exportref(%s)", erv.ObjectID)
}
func (erv ExportRefValue) VisitAssociated(_ Visitor) (stop bool) { return false }

// GetShallowSize returns the size of an ExportRefValue for alloc-gas
// accounting. Uses the same size as RefValue since they're structurally
// equivalent (one ObjectID string).
func (erv ExportRefValue) GetShallowSize() int64 { return allocRefValue }

// ExportValues exports multiple TypedValues for JSON serialization.
// It walks the value tree and:
//   - Replaces persisted (real) objects with RefValue{ObjectID: ...}
//   - Breaks cycles in ephemeral (unreal) objects with ExportRefValue{ObjectID: ":N"}
//   - Copies all values defensively to prevent accidental mutation
//
// The result is suitable for amino.MarshalJSON() serialization.
//
// The walk aborts with ErrExportSizeExceeded as soon as the estimated
// serialized size of the tree exceeds maxBytes, before the copy completes and
// before anything is marshaled — a crafted value tree must not be able to
// force an unbounded export walk + JSON marshal. maxBytes <= 0 disables the
// bound and is only for callers whose input is trusted; anything reachable
// from an ABCI query must pass a real budget.
func ExportValues(tvs []TypedValue, maxBytes int64) ([]TypedValue, error) {
	return withExportLimit(maxBytes, func(lim *exportLimiter) []TypedValue {
		seen := newExportSeen()
		result := make([]TypedValue, len(tvs))
		for i, tv := range tvs {
			result[i] = exportValue(tv, seen, lim)
		}
		return result
	})
}

// ExportObject exports a single Object for JSON serialization.
// The object is expanded inline (depth 0), but nested real objects
// become RefValue references. Ephemeral cycles are broken with
// ExportRefValue{":N"} references.
//
// As with ExportValues, the walk aborts with ErrExportSizeExceeded once the
// estimate exceeds maxBytes; maxBytes <= 0 disables the bound.
func ExportObject(obj Object, maxBytes int64) (Value, error) {
	return withExportLimit(maxBytes, func(lim *exportLimiter) Value {
		seen := newExportSeen()
		return exportObjectToValue(obj, seen, lim)
	})
}

// withExportLimit runs an export walk under a size budget: it builds the
// limiter (nil when maxBytes <= 0, i.e. unbounded), and recovers the
// ErrExportSizeExceeded / ErrExportDepthExceeded panic that the walk raises when
// it overshoots the size budget or nests past maxExportDepth, returning it as a
// clean error. Any other panic is re-raised unchanged.
func withExportLimit[T any](maxBytes int64, walk func(*exportLimiter) T) (result T, err error) {
	var lim *exportLimiter
	if maxBytes > 0 {
		lim = &exportLimiter{max: maxBytes, maxDepth: maxExportDepth}
	}
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok &&
				(errors.Is(e, ErrExportSizeExceeded) || errors.Is(e, ErrExportDepthExceeded)) {
				var zero T
				result, err = zero, e
				return
			}
			// Not the size guard: re-raise. The stack restarts at this
			// frame, which is acceptable — the walk's own panics (unexpected
			// value or type kinds) are bugs, and the query layer's recover
			// still reports them.
			panic(r)
		}
	}()
	return walk(lim), nil
}

// exportValue exports a TypedValue, replacing objects with refs. Every nested
// value is entered through here, so this is the single choke point where the
// depth bound is counted and enforced; resolving this value's own V stays at
// the same level, since that is the same node.
//
// The peer-level hops it does not count — a pointer or slice base, a func or
// block parent — are structurally bounded by the source: a callee block's
// parent is its closure, not its caller, so runtime recursion does not extend
// those chains. Only value nesting can be driven arbitrarily deep by a query.
func exportValue(tv TypedValue, seen *exportSeen, lim *exportLimiter) TypedValue {
	lim.enter()
	defer lim.leave()
	lim.add(exportNodeEst)
	result := TypedValue{N: tv.N}
	if tv.T != nil {
		result.T = exportRefOrCopyType(tv.T, seen, lim)
	}
	if obj, ok := tv.V.(Object); ok {
		// An ephemeral array or struct first expanded by value is expanded
		// at every such occurrence (see ExportRefValue).
		switch obj.(type) {
		case *ArrayValue, *StructValue:
			if !obj.GetIsReal() {
				if e, before := seen.ids[obj]; !before || e.byValue {
					result.V = seen.expand(obj, true, lim)
					return result
				}
			}
		}
		result.V = exportToRefOrCopy(obj, seen, lim)
		return result
	}
	if tv.V != nil {
		result.V = exportCopyValue(tv.V, seen, lim)
	}
	return result
}

// exportObjectToValue exports an Object, expanding it inline.
// Nested real objects become RefValue. Ephemeral cycles are broken.
func exportObjectToValue(obj Object, seen *exportSeen, lim *exportLimiter) Value {
	if obj == nil {
		return nil
	}

	// Unwrap HeapItemValue: if the inner value is an Object (ephemeral case),
	// export the inner object directly. For persisted HeapItemValues, the inner
	// value is a RefValue (not an Object), so this is a no-op.
	if hiv, ok := obj.(*HeapItemValue); ok {
		if innerObj, ok := hiv.Value.V.(Object); ok {
			obj = innerObj
		}
	}

	// Check for cycles
	if e, exists := seen.ids[obj]; exists {
		if obj.GetIsReal() {
			return RefValue{
				ObjectID: obj.GetObjectID(),
			}
		}
		return ExportRefValue{
			ObjectID: ":" + strconv.Itoa(e.n),
		}
	}

	// Expand inline
	return seen.expand(obj, false, lim)
}

// exportToRefOrCopy converts an Object to a RefValue if it's persisted,
// or copies it inline if it's ephemeral.
// This is analogous to realm.go's toRefValue but handles unreal objects
// by assigning synthetic cycle-breaking IDs instead of panicking.
func exportToRefOrCopy(val Value, seen *exportSeen, lim *exportLimiter) Value {
	if ref, ok := val.(RefValue); ok {
		return ref
	}

	oo, ok := val.(Object)
	if !ok {
		panic("unexpected error converting to ref value")
	}

	// Packages always become refs
	if pv, ok := val.(*PackageValue); ok {
		return RefValue{PkgPath: pv.PkgPath}
	}

	// Real (persisted) objects always become RefValue with their real ObjectID.
	// Their children are already RefValues in the store, so cycles are impossible.
	if oo.GetIsReal() {
		return RefValue{
			ObjectID: oo.GetObjectID(),
			Hash:     oo.GetHash(),
		}
	}

	// Unreal (ephemeral) objects: check for cycles
	if e, exists := seen.ids[oo]; exists {
		return ExportRefValue{
			ObjectID: ":" + strconv.Itoa(e.n),
		}
	}

	// Not yet seen: assign ID, copy inline
	return seen.expand(oo, false, lim)
}

// exportCopyValue creates a defensive copy of a Value with refs for objects.
// This mirrors realm.go's copyValueWithRefs but handles unreal objects.
func exportCopyValue(val Value, seen *exportSeen, lim *exportLimiter) Value {
	switch cv := val.(type) {
	case nil:
		return nil
	case StringValue:
		lim.addString(string(cv))
		return cv
	case BigintValue:
		// Amino emits the decimal text. 1 digit ≈ 3.32 bits; ÷3 over-charges
		// conservatively, as in bounded_strings.go.
		if cv.V != nil {
			lim.add(int64(cv.V.BitLen())/3 + 1)
		}
		return cv
	case BigdecValue:
		// Amino emits RatString() (rat form) or a hex-float text (float form),
		// not a small constant: a rat component runs up to ratOverflowBits and a
		// float mantissa up to BigdecFloatPrec, both far past exportNodeEst.
		// Charge the emitted length; 1 digit/hex-nibble ≈ 3.32 bits, so ÷3
		// over-charges, as for BigintValue above.
		switch {
		case cv.V != nil:
			lim.add(int64(cv.V.Num().BitLen()+cv.V.Denom().BitLen())/3 + 1)
		case cv.F != nil:
			lim.add(int64(cv.F.Prec())/3 + 1)
		}
		return cv
	case DataByteValue:
		panic("cannot copy data byte value")
	case PointerValue:
		if cv.Base == nil {
			panic("pointer with nil base")
		}
		return PointerValue{
			Base:  exportToRefOrCopy(cv.Base, seen, lim),
			Index: cv.Index,
		}
	case *ArrayValue:
		if cv.Data == nil {
			// Pre-charge the element count before allocating the backing
			// slice: cv.List length is caller-controllable (e.g. make([]T,
			// n)), so charging only inside the loop would let the full
			// len(cv.List)*sizeof(TypedValue) allocation happen first. Each
			// element is then charged again as it is walked; the resulting
			// double charge is deliberate headroom, not an accident.
			lim.add(int64(len(cv.List)) * exportNodeEst)
			list := make([]TypedValue, len(cv.List))
			for i, etv := range cv.List {
				list[i] = exportValue(etv, seen, lim)
			}
			return &ArrayValue{
				ObjectInfo: cv.ObjectInfo.Copy(),
				List:       list,
			}
		}
		// []byte-backed array: amino serializes Data as base64 (~4/3× the
		// raw length). Charge that before copying so a large byte array is
		// rejected before cp() duplicates it. The binary object endpoint
		// shares this walk but emits raw bytes, so it is rejected ~25%
		// earlier than its output warrants; see keeper.exportObject.
		lim.add(int64(len(cv.Data)) * 4 / 3)
		return &ArrayValue{
			ObjectInfo: cv.ObjectInfo.Copy(),
			Data:       cp(cv.Data),
		}
	case *SliceValue:
		return &SliceValue{
			Base:   exportToRefOrCopy(cv.Base, seen, lim),
			Offset: cv.Offset,
			Length: cv.Length,
			Maxcap: cv.Maxcap,
		}
	case *StructValue:
		// No pre-charge here (nor in *Block or exportCopyMethods below): the
		// count comes from a declaration, so it cannot be inflated per query
		// the way an array length can.
		fields := make([]TypedValue, len(cv.Fields))
		for i, ftv := range cv.Fields {
			fields[i] = exportValue(ftv, seen, lim)
		}
		return &StructValue{
			ObjectInfo: cv.ObjectInfo.Copy(),
			Fields:     fields,
		}
	case *FuncValue:
		source := exportRefNode(cv.Source, lim)
		var parent Value
		if cv.Parent != nil {
			parent = exportToRefOrCopy(cv.Parent, seen, lim)
		}
		captures := make([]TypedValue, len(cv.Captures))
		for i, ctv := range cv.Captures {
			captures[i] = exportValue(ctv, seen, lim)
		}
		if cv.nativeBody != nil && cv.NativePkg == "" {
			panic("cannot copy function value with native body when there is no native package")
		}
		// Emitted identifiers, charged for the same reason as field
		// names/tags (see exportCopyFieldsWithRefs).
		lim.add(int64(len(cv.Name) + len(cv.PkgPath) +
			len(cv.NativePkg) + len(cv.NativeName)))
		lim.addString(cv.FileName)
		// The fields no string charge covers: the type tag, ObjectInfo, the
		// booleans and every field name. A closure emits 293 bytes of them,
		// and 350 when its ObjectInfo carries an OwnerID.
		lim.add(14 * exportNodeEst)
		ft := exportCopyTypeWithRefs(cv.Type, seen, lim)
		return &FuncValue{
			ObjectInfo: cv.ObjectInfo.Copy(),
			Type:       ft,
			IsMethod:   cv.IsMethod,
			Source:     source,
			Name:       cv.Name,
			Parent:     parent,
			Captures:   captures,
			FileName:   cv.FileName,
			PkgPath:    cv.PkgPath,
			NativePkg:  cv.NativePkg,
			NativeName: cv.NativeName,
			Crossing:   cv.Crossing,
		}
	case *BoundMethodValue:
		// cv.Func is typed *FuncValue, not Value, so it can't carry a
		// RefValue/ExportRefValue back-reference. This mirrors realm.go's
		// copyValueWithRefs pattern. Safe because a BoundMethodValue holds
		// a unique, freshly-constructed FuncValue instance that is not
		// shared with any other traversal path (BoundMethodValue is
		// created at bind time, not deduplicated). If that invariant ever
		// changes, this branch would re-expand a shared FuncValue inline
		// instead of emitting an ExportRefValue — the exported output
		// would still be correct, just potentially larger.
		var fnc *FuncValue // nil for a lazy interface bind (resolved at call)
		if cv.Func != nil {
			fnc = exportCopyValue(cv.Func, seen, lim).(*FuncValue)
		}
		rtv := exportValue(cv.Receiver, seen, lim)
		// Method / MethodPkg are emitted verbatim per node, and for a lazy
		// interface bind (Func == nil) the *FuncValue name charge above never
		// runs — so charge them here for the same reason field names/tags are
		// charged in exportCopyFieldsWithRefs. Method is an caller-controlled
		// identifier re-emitted once per element of a slice of method values;
		// without this a long method name bypasses the budget (see
		// TestExportValuesLimit_BoundMethodNameCharged).
		lim.add(int64(len(cv.Method) + len(cv.MethodPkg)))
		return &BoundMethodValue{
			ObjectInfo: cv.ObjectInfo.Copy(),
			Func:       fnc,
			Receiver:   rtv,
			Method:     cv.Method,
			MethodPkg:  cv.MethodPkg,
		}
	case *MapValue:
		list := &MapList{}
		for cur := cv.List.Head; cur != nil; cur = cur.Next {
			key2 := exportValue(cur.Key, seen, lim)
			val2 := exportValue(cur.Value, seen, lim)
			list.Append(nil, key2).Value = val2
		}
		return &MapValue{
			ObjectInfo: cv.ObjectInfo.Copy(),
			List:       list,
		}
	case TypeValue:
		// Export the type as a reference, not inline. Consumers that
		// need the full definition (e.g. struct field names, method set)
		// resolve the TypeID via the vm/qtype_json query endpoint.
		// Keeping this symmetric with field-position types (which also
		// go through exportRefOrCopyType at Layer 1) gives a uniform
		// wire shape and smaller JSON payloads.
		return toTypeValue(exportRefOrCopyType(cv.Type, seen, lim))
	case *PackageValue:
		return RefValue{PkgPath: cv.PkgPath}
	case *Block:
		source := exportRefNode(cv.Source, lim)
		vals := make([]TypedValue, len(cv.Values))
		for i, tv := range cv.Values {
			vals[i] = exportValue(tv, seen, lim)
		}
		var bparent Value
		if cv.Parent != nil {
			bparent = exportToRefOrCopy(cv.Parent, seen, lim)
		}
		return &Block{
			ObjectInfo: cv.ObjectInfo.Copy(),
			Source:     source,
			Values:     vals,
			Parent:     bparent,
			Blank:      TypedValue{},
		}
	case RefValue:
		return cv
	case *HeapItemValue:
		return &HeapItemValue{
			ObjectInfo: cv.ObjectInfo.Copy(),
			Value:      exportValue(cv.Value, seen, lim),
		}
	default:
		panic(fmt.Sprintf("unexpected type %v", reflect.TypeOf(val)))
	}
}

// exportRefOrCopyType replaces DeclaredTypes with RefType, copies others.
func exportRefOrCopyType(typ Type, seen *exportSeen, lim *exportLimiter) Type {
	if dt, ok := typ.(*DeclaredType); ok {
		// Computed before charging: TypeID's length is bounded by the
		// declaration, so it cannot be the thing that blows the budget.
		id := dt.TypeID()
		// The RefType node and its ID are both emitted here; this branch
		// never reaches exportCopyTypeWithRefs, so charge them locally.
		lim.add(exportNodeEst)
		lim.addString(string(id))
		return RefType{ID: id}
	}
	return exportCopyTypeWithRefs(typ, seen, lim)
}

// exportCopyTypeWithRefs copies a type, replacing DeclaredTypes with RefType.
func exportCopyTypeWithRefs(typ Type, seen *exportSeen, lim *exportLimiter) Type {
	lim.add(exportNodeEst)
	switch ct := typ.(type) {
	case nil:
		panic("cannot copy nil types")
	case PrimitiveType:
		return ct
	case *PointerType:
		return &PointerType{
			Elt: exportRefOrCopyType(ct.Elt, seen, lim),
		}
	case FieldType:
		panic("cannot copy field types")
	case *ArrayType:
		return &ArrayType{
			Len: ct.Len,
			Elt: exportRefOrCopyType(ct.Elt, seen, lim),
			Vrd: ct.Vrd,
		}
	case *SliceType:
		return &SliceType{
			Elt: exportRefOrCopyType(ct.Elt, seen, lim),
			Vrd: ct.Vrd,
		}
	case *StructType:
		lim.add(int64(len(ct.PkgPath)))
		return &StructType{
			PkgPath: ct.PkgPath,
			Fields:  exportCopyFieldsWithRefs(ct.Fields, seen, lim),
		}
	case *FuncType:
		return &FuncType{
			Params:  exportCopyFieldsWithRefs(ct.Params, seen, lim),
			Results: exportCopyFieldsWithRefs(ct.Results, seen, lim),
		}
	case *MapType:
		return &MapType{
			Key:   exportRefOrCopyType(ct.Key, seen, lim),
			Value: exportRefOrCopyType(ct.Value, seen, lim),
		}
	case *InterfaceType:
		lim.add(int64(len(ct.PkgPath) + len(ct.Generic)))
		return &InterfaceType{
			PkgPath: ct.PkgPath,
			Methods: exportCopyFieldsWithRefs(ct.Methods, seen, lim),
			Generic: ct.Generic,
		}
	case *TypeType:
		return &TypeType{}
	case *DeclaredType:
		// Likely dead code. Every path that could hand a *DeclaredType
		// to this function now routes through exportRefOrCopyType at
		// Layer 1 instead, which collapses DeclaredTypes to RefType{ID}
		// before reaching this switch: field/element types via
		// exportCopyFieldsWithRefs, TypeValue positions in
		// exportCopyValue, and tv.T in exportValue. *FuncValue.Type and
		// method mtv.T are *FuncType, never DeclaredType.
		// DeclaredType.Base is invariantly non-DeclaredType per the
		// types.go:1441 doc comment (enforced by declareWith/baseOf).
		// Kept as defensive code; if a future caller hands in a
		// DeclaredType directly, the inlined form here + exportCopyMethods
		// below both still produce correct output.
		lim.add(int64(len(ct.PkgPath) + len(ct.Name)))
		dt := &DeclaredType{
			PkgPath: ct.PkgPath,
			Name:    ct.Name,
			Base:    exportCopyTypeWithRefs(ct.Base, seen, lim),
			Methods: exportCopyMethods(ct.Methods, seen, lim),
		}
		return dt
	case *PackageType:
		return &PackageType{}
	case *ChanType:
		return &ChanType{
			Dir: ct.Dir,
			Elt: exportRefOrCopyType(ct.Elt, seen, lim),
		}
	case blockType:
		return blockType{}
	case *tupleType:
		elts2 := make([]Type, len(ct.Elts))
		for i, elt := range ct.Elts {
			elts2[i] = exportRefOrCopyType(elt, seen, lim)
		}
		return &tupleType{
			Elts: elts2,
		}
	case RefType:
		lim.addString(string(ct.ID))
		return RefType{ID: ct.ID}
	case heapItemType:
		return ct
	default:
		panic(fmt.Sprintf("unexpected type %v", typ))
	}
}

func exportCopyFieldsWithRefs(fields []FieldType, seen *exportSeen, lim *exportLimiter) []FieldType {
	// Pre-charge the field count before allocating the backing slice, then
	// charge each field's emitted strings: Name/Tag/PkgPath are copied out
	// verbatim and are caller-controlled. This is the site of the bypass
	// described in exportNodeEst's doc comment — do not reduce these to a
	// per-node charge.
	lim.add(int64(len(fields)) * exportNodeEst)
	fieldsCpy := make([]FieldType, len(fields))
	for i, field := range fields {
		lim.add(int64(len(field.Name) + len(field.PkgPath)))
		lim.addString(string(field.Tag))
		fieldsCpy[i] = FieldType{
			Name:     field.Name,
			Type:     exportRefOrCopyType(field.Type, seen, lim),
			Embedded: field.Embedded,
			Tag:      field.Tag,
			PkgPath:  field.PkgPath,
		}
	}
	return fieldsCpy
}

// exportCopyMethods is reached only from the *DeclaredType branch of
// exportCopyTypeWithRefs, which is itself likely dead code post-fix
// (see comment there). Kept as defensive code. One caveat if it does
// ever fire: V is expanded via exportCopyValue rather than
// exportToRefOrCopy, so if the same *FuncValue is reachable elsewhere
// in the exported tree (e.g. via a BoundMethodValue holding it), it
// gets re-expanded inline rather than deduplicated. Acceptable because
// the inlined copies are byte-identical; a consumer sees duplication
// but not inconsistency.
func exportCopyMethods(methods []TypedValue, seen *exportSeen, lim *exportLimiter) []TypedValue {
	res := make([]TypedValue, len(methods))
	for i, mtv := range methods {
		res[i] = TypedValue{
			T: exportCopyTypeWithRefs(mtv.T, seen, lim),
			V: exportCopyValue(mtv.V, seen, lim),
		}
	}
	return res
}
