package gnolang

import (
	"fmt"
	"math/bits"
	"sync/atomic"
	"unsafe"

	"github.com/gnolang/gno/tm2/pkg/overflow"
	"github.com/gnolang/gno/tm2/pkg/store"
)

// Keeps track of in-memory allocations.
// In the future, allocations within realm boundaries will be
// (optionally?) condensed (objects to be GC'd will be discarded),
// but for now, allocations strictly increment across the whole tx.
//
// A nil *Allocator is valid: every method is nil-safe. It tracks no allocation
// budget and charges no gas, and stamps new objects only by their declared
// realm type (getDeclaredPkgID); the executing-realm stamp is skipped, since
// nil carries no realm context (equivalent to a zero currentRealmID). This
// serves the handful of pure-function / no-Machine paths (e.g. MapList.Append
// for MapItems, IntType-only conversions, uverse and package init) that must
// construct values without a budget. Because nil holds no mutable state, it is
// also safe to share across goroutines.
type Allocator struct {
	maxBytes int64
	bytes    int64
	collect  func() (left int64, ok bool) // gc callback
	gasMeter store.GasMeter

	// currentRealmID mirrors m.Realm.ID at all times. Synced via
	// Machine.setRealm at every realm transition. Used by allocator
	// constructors to stamp PkgID onto newly-allocated objects'
	// ObjectInfo without needing a *Machine reference. Zero when
	// m.Realm is nil.
	currentRealmID PkgID
	// currentRealmPath mirrors m.Realm.Path; used in
	// checkConstructionTime's panic message so users see a readable
	// realm path rather than an opaque PkgID hex.
	currentRealmPath string
	// scratch numbers the active read-only stretch (0: none); objects
	// allocated in it carry the number and it may write them while unreal.
	scratch uint32
	v3Epoch uint32 // Interrealm v3 D1 read-only stretch epoch (0: none)
	// viewHoldID is the realm whose values code may hold while view-only
	// (setViewOnly clears currentRealmID): the realm current on entry.
	viewHoldID PkgID
	// s3Written: a by-value stretch marked some object s3Written this
	// transaction; here, not on the Machine, as MsgRun's init and main share it.
	s3Written bool
	// handHold, while handOver is set, is the realm handing arguments over:
	// function values are judged against it instead of holdRealm.
	handHold PkgID
	handOver bool
	// store loads a stored function value a strip must copy.
	store Store

	// anchors holds destinations that have been allocated but are not yet
	// reachable from any GC root: composite-literal element buffers,
	// struct field buffers, default-value fills and call argument lists,
	// while they are being filled. GarbageCollect visits them alongside
	// the machine's own roots.
	//
	// An anchor is either a TypedValue buffer (the common case: a Go-local
	// []TypedValue filled one entry at a time) or a whole object, for a
	// destination whose entries are not a flat slice — doOpMapLit fills a
	// MapValue's linked list, which cannot be expressed as a buffer.
	//
	// Without this, a fill that trips the cap part-way through is a cap
	// bypass rather than a refusal: Reset()+Recount() cannot see the
	// buffer, so the elements written so far vanish from the tally, the
	// retried Allocate succeeds against the freed headroom, and the next
	// element repeats it. The literal keeps growing while bytes stays
	// flat.
	//
	// Strict LIFO and never spans an op boundary: Machine.runOnce
	// truncates back to its entry depth when it catches a panic.
	anchors []anchor
}

// anchor is one entry of Allocator.anchors: exactly one of tvs and obj is
// set. See the anchors field.
type anchor struct {
	tvs []TypedValue
	obj Value
}

// Allocation size constants for gas metering.
//
// Raw sizes (_alloc*) are unsafe.Sizeof for each GnoVM value type.
// These must be updated when struct fields change.
// Run `go run misc/devtools/checksize.go` to verify.
//
// Composite sizes (alloc*) represent total heap cost:
//
//	_allocHeap: Go runtime per-object overhead (conservative).
//
//	By-pointer types (*StructValue, *FuncValue, etc.) implement
//	Value with pointer receivers. Creating one heap-allocates the
//	struct. Cost: _allocHeap + sizeof.
//
//	By-value types (PointerValue, RefValue, etc.) implement Value
//	with value receivers. Storing in TypedValue.V (an interface)
//	escapes them to heap. Cost: _allocHeap + sizeof.
//
//	BigintValue/BigdecValue are pointer-sized (8 bytes) and don't
//	escape, but their internal *big.Int/*apd.Decimal are heap-
//	allocated. _allocBigint/_allocBigdec estimate that cost.
//
//	Variable-size components (string bytes, slice items, struct
//	fields, map items) are counted separately per element.
const (
	_allocHeap = 32 // Go heap allocation overhead (conservative)

	// By-value types (value receivers on Value interface).
	// Escape to heap when stored in TypedValue.V.
	_allocPointerValue = 32 // unsafe.Sizeof(PointerValue{})
	_allocRefValue     = 72 // unsafe.Sizeof(RefValue{})
	_allocTypeValue    = 16 // unsafe.Sizeof(TypeValue{})
	_allocTypedValue   = 40 // unsafe.Sizeof(TypedValue{})

	// By-pointer types (pointer receivers on Value interface).
	// Heap-allocated; *T stored in TypedValue.V.
	_allocStructValue      = 176 // unsafe.Sizeof(StructValue{})
	_allocArrayValue       = 200 // unsafe.Sizeof(ArrayValue{})
	_allocSliceValue       = 40  // unsafe.Sizeof(SliceValue{})
	_allocFuncValue        = 352 // unsafe.Sizeof(FuncValue{})
	_allocMapValue         = 168 // unsafe.Sizeof(MapValue{})
	_allocBoundMethodValue = 232 // unsafe.Sizeof(BoundMethodValue{})
	_allocBlock            = 536 // unsafe.Sizeof(Block{})
	_allocPackageValue     = 296 // unsafe.Sizeof(PackageValue{}) — interrealm v2 +24 bytes for PkgID field (Hashlet + alignment)
	_allocHeapItemValue    = 192 // unsafe.Sizeof(HeapItemValue{})
	_allocRefNode          = 88  // unsafe.Sizeof(RefNode{}) -- TODO verify
	_allocDefer            = 48  // unsafe.Sizeof(Defer{})

	// Estimated heap sizes for pointed-to objects.
	// BigintValue and BigdecValue are just 8-byte pointers;
	// these estimate the *big.Int / *apd.Decimal internals.
	_allocBigint = 200 // estimated: big.Int + typical nat slice
	_allocBigdec = 200 // estimated: apd.Decimal + internals
	_allocType   = 200 // estimated: average Type implementation
	_allocAny    = 200 // estimated: generic fallback

)

const (
	// StringValue is a Go string (16 bytes, by value).
	// Bytes are counted separately via allocStringByte.
	allocString     = _allocHeap + 16
	allocStringByte = 1

	// BigintValue (8 bytes, fits in interface word, no escape).
	// Cost is the internal *big.Int heap object.
	allocBigint     = _allocHeap + _allocBigint
	allocBigintByte = 1

	// BigdecValue (8 bytes, fits in interface word, no escape).
	// Cost is the internal *apd.Decimal heap object.
	allocBigdec     = _allocHeap + _allocBigdec
	allocBigdecByte = 1

	// PointerValue (32 bytes, by value, escapes to heap via interface).
	allocPointer = _allocHeap + _allocPointerValue

	// By-pointer types: _allocHeap + sizeof.
	allocArray       = _allocHeap + _allocArrayValue
	allocArrayItem   = _allocTypedValue
	allocSlice       = _allocHeap + _allocSliceValue
	allocStruct      = _allocHeap + _allocStructValue
	allocStructField = _allocTypedValue
	allocFunc        = _allocHeap + _allocFuncValue
	allocMap         = _allocHeap + _allocMapValue
	allocMapItem     = _allocTypedValue * 2 // key + value TypedValues
	allocBoundMethod = _allocHeap + _allocBoundMethodValue
	allocBlock       = _allocHeap + _allocBlock
	allocBlockItem   = _allocTypedValue
	allocHeapItem    = _allocHeap + _allocHeapItemValue
	allocPackage     = _allocHeap + _allocPackageValue

	// RefValue (72 bytes, by value, escapes to heap via interface).
	allocRefValue = _allocHeap + _allocRefValue
	// RefNode (88 bytes, by value).
	allocRefNode = _allocHeap + _allocRefNode

	// Type is an interface; implementations vary.
	allocType = _allocHeap + _allocType

	allocDataByte   = 1
	allocTypedValue = _allocTypedValue
	// allocDefer is one pending Defer record; its Args are allocTypedValue each.
	allocDefer = _allocHeap + _allocDefer
)

func init() {
	check := func(name string, constant uintptr, actual uintptr) {
		if constant != actual {
			panic("alloc constant " + name + " is stale; update to match unsafe.Sizeof")
		}
	}
	check("_allocPointerValue", _allocPointerValue, unsafe.Sizeof(PointerValue{}))
	check("_allocStructValue", _allocStructValue, unsafe.Sizeof(StructValue{}))
	check("_allocArrayValue", _allocArrayValue, unsafe.Sizeof(ArrayValue{}))
	check("_allocSliceValue", _allocSliceValue, unsafe.Sizeof(SliceValue{}))
	check("_allocFuncValue", _allocFuncValue, unsafe.Sizeof(FuncValue{}))
	check("_allocMapValue", _allocMapValue, unsafe.Sizeof(MapValue{}))
	check("_allocBoundMethodValue", _allocBoundMethodValue, unsafe.Sizeof(BoundMethodValue{}))
	check("_allocBlock", _allocBlock, unsafe.Sizeof(Block{}))
	check("_allocPackageValue", _allocPackageValue, unsafe.Sizeof(PackageValue{}))
	check("_allocTypeValue", _allocTypeValue, unsafe.Sizeof(TypeValue{}))
	check("_allocTypedValue", _allocTypedValue, unsafe.Sizeof(TypedValue{}))
	check("_allocRefValue", _allocRefValue, unsafe.Sizeof(RefValue{}))
	check("_allocDefer", _allocDefer, unsafe.Sizeof(Defer{}))
	check("_allocHeapItemValue", _allocHeapItemValue, unsafe.Sizeof(HeapItemValue{}))
}

// allocGasTable[k] = gas for a Go heap allocation of 2^k bytes.
// 1 gas = 1 nanosecond on reference hardware.
// Calibrated from Go 1.24 / linux / amd64 benchmarks on DigitalOcean Dedicated (2-core).
// CPU: Intel Xeon Platinum 8168 @ 2.70GHz.
//
// Model: entries [0]-[5] (1B-32B) are exact benchmark medians. Entries [6]-[30]
// use a power-law fit: ns = 0.47 × size^0.925 (straight line in log-log space).
// At runtime, allocGas uses bits.Len64 + linear interpolation (O(1), ~1.5ns).
//
// See gnovm/cmd/calibrate/ for benchmarks, data, and regeneration instructions.
var allocGasTable = [32]int64{
	12,        // 2^0  =       1B   (12ns)
	13,        // 2^1  =       2B   (13ns)
	13,        // 2^2  =       4B   (13ns)
	15,        // 2^3  =       8B   (15ns)
	23,        // 2^4  =      16B   (23ns)
	27,        // 2^5  =      32B   (27ns)
	36,        // 2^6  =      64B   (36ns)
	52,        // 2^7  =     128B   (52ns)
	82,        // 2^8  =     256B   (82ns)
	145,       // 2^9  =     512B   (145ns)
	241,       // 2^10 =      1KB   (241ns)
	458,       // 2^11 =      2KB   (458ns)
	848,       // 2^12 =      4KB   (848ns)
	1637,      // 2^13 =      8KB   (1637ns)
	2798,      // 2^14 =     16KB   (2798ns)
	5520,      // 2^15 =     32KB   (5520ns)
	10611,     // 2^16 =     64KB   (10611ns)
	23513,     // 2^17 =    128KB   (23513ns)
	49114,     // 2^18 =    256KB   (49114ns)
	75155,     // 2^19 =    512KB   (75155ns)
	195342,    // 2^20 =      1MB   (195342ns)
	195342,    // 2^21 =      2MB   (bench: 171176ns, clamped to entry[20] for monotonicity)
	275629,    // 2^22 =      4MB   (275629ns)
	1188110,   // 2^23 =      8MB   (1188110ns)
	2544343,   // 2^24 =     16MB   (2544343ns)
	4987722,   // 2^25 =     32MB   (4987722ns)
	9789111,   // 2^26 =     64MB   (9789111ns)
	19398830,  // 2^27 =    128MB   (19398830ns)
	38412058,  // 2^28 =    256MB   (38412058ns)
	76146343,  // 2^29 =    512MB   (76146343ns)
	153376629, // 2^30 =      1GB   (153376629ns)
	291415595, // 2^31 =      2GB   (power-law extrapolation: ~1.9x from 1GB)
}

// allocGas returns the gas cost for a heap allocation of the given size
// in bytes. Uses a lookup table indexed by floor(log2(size)) with linear
// interpolation, giving O(1) cost (~1.5ns via CLZ instruction).
func allocGas(size int64) int64 {
	if size <= 1 {
		return allocGasTable[0]
	}
	k := bits.Len64(uint64(size)) - 1 // floor(log2(size))
	if k >= 31 {
		return allocGasTable[31]
	}
	lo := allocGasTable[k]
	hi := allocGasTable[k+1]
	frac := size - (int64(1) << k)
	span := int64(1) << k
	return lo + (hi-lo)*frac/span
}

func NewAllocator(maxBytes int64) *Allocator {
	if maxBytes == 0 {
		return nil
	}
	return &Allocator{
		maxBytes: maxBytes,
	}
}

// PushAnchor marks tvs as under construction; see Allocator.anchors.
// Pair every PushAnchor with a PopAnchor, and only pop once the object
// that owns tvs is reachable from another GC root — with no allocation
// between the pop and that point, since GC can only run from Allocate.
func (alloc *Allocator) PushAnchor(tvs []TypedValue) {
	if alloc == nil {
		return
	}
	alloc.anchors = append(alloc.anchors, anchor{tvs: tvs})
}

// PushAnchorValue marks a whole object as under construction, for a
// destination whose entries are not a flat []TypedValue and so cannot be
// anchored with PushAnchor — a MapValue's linked list, for instance. GC
// visits obj through the ordinary visitor, so everything already written
// into it is counted. Same pairing rule as PushAnchor.
func (alloc *Allocator) PushAnchorValue(obj Value) {
	if alloc == nil {
		return
	}
	alloc.anchors = append(alloc.anchors, anchor{obj: obj})
}

func (alloc *Allocator) PopAnchor() {
	if alloc == nil {
		return
	}
	alloc.anchors = alloc.anchors[:len(alloc.anchors)-1]
}

// AnchorDepth and TruncateAnchors let the op loop drop anchors left
// behind by an op that panicked part-way through a fill.
func (alloc *Allocator) AnchorDepth() int {
	if alloc == nil {
		return 0
	}
	return len(alloc.anchors)
}

func (alloc *Allocator) TruncateAnchors(depth int) {
	if alloc == nil || len(alloc.anchors) <= depth {
		return
	}
	clear(alloc.anchors[depth:])
	alloc.anchors = alloc.anchors[:depth]
}

func (alloc *Allocator) SetGCFn(f func() (int64, bool)) {
	if alloc == nil {
		return
	}
	alloc.collect = f
}

// GetGasMeter returns the gas meter wired to this allocator (or nil).
// Used by NewMachineWithOptions when a sub-Machine inherits the
// preprocess allocator from the store and needs the same gas meter for
// CPU-gas charging via m.incrCPU.
func (alloc *Allocator) GetGasMeter() store.GasMeter {
	if alloc == nil {
		return nil
	}
	return alloc.gasMeter
}

func (alloc *Allocator) SetGasMeter(gasMeter store.GasMeter) {
	if alloc == nil {
		return
	}
	alloc.gasMeter = gasMeter
}

func (alloc *Allocator) MemStats() string {
	if alloc == nil {
		return "nil allocator"
	} else {
		return fmt.Sprintf("Allocator{maxBytes:%d, bytes:%d}", alloc.maxBytes, alloc.bytes)
	}
}

func (alloc *Allocator) Status() (maxBytes int64, bytes int64) {
	if alloc == nil {
		return 0, 0
	}
	return alloc.maxBytes, alloc.bytes
}

func (alloc *Allocator) Reset() *Allocator {
	if alloc == nil {
		return nil
	}
	alloc.bytes = 0
	return alloc
}

// Recount adds size to bytes without charging gas.
// Used during GC re-walk to re-count surviving objects
// without double-charging for already-paid allocations.
func (alloc *Allocator) Recount(size int64) {
	if alloc == nil {
		return
	}
	alloc.bytes += size
}

// Fork creates a new Allocator with the same limits but no gasMeter
// or GC callback. The caller must set these via SetGasMeter/SetGCFn
// if gas charging or GC is needed (e.g. for transactions).
// Query contexts intentionally omit the gasMeter.
func (alloc *Allocator) Fork() *Allocator {
	if alloc == nil {
		return nil
	}
	return &Allocator{
		maxBytes: alloc.maxBytes,
		bytes:    alloc.bytes,
	}
}

// allocMustFit returns v when ok is true. When ok is false (overflow), it panics
// with a recoverable *Exception matching Go's "makeslice: len out of range"
// (the plain overflow.Addp/Mulp variants use a bare Go string, which Gno
// cannot recover() from). Scoped to slice/array allocators only.
func allocMustFit(v int64, ok bool) int64 {
	if !ok {
		panic(&Exception{Value: typedRuntimeError("runtime error: makeslice: len out of range")})
	}
	return v
}

func (alloc *Allocator) Allocate(size int64) {
	if alloc == nil {
		// nil allocator: no budget to track. See the Allocator type doc.
		return
	}
	if overflow.Addp(alloc.bytes, size) > alloc.maxBytes {
		if alloc.collect == nil {
			// Forked allocators (e.g. the store's tx-scoped allocator
			// before NewMachineWithOptions installs a GC callback, and
			// query-path store allocators which never get one) have no
			// collect function — there's nothing to GC, so cap is final.
			panic("allocation limit exceeded (no GC)")
		}
		if left, ok := alloc.collect(); !ok {
			// GC could not free enough.
			panic("allocation limit exceeded")
		} else {
			if debug {
				debug.Printf("GC finished, %d left after GC, required size: %d\n", left, size)
			}
			// retry after GC
			alloc.bytes += size
			if alloc.bytes > alloc.maxBytes {
				panic("allocation limit exceeded")
			}
		}
	} else {
		alloc.bytes += size
	}

	// Charge allocation gas based on calibrated lookup table.
	// Models actual CPU time of Go's malloc + zero-fill.
	if alloc.gasMeter != nil {
		alloc.gasMeter.ConsumeGas(allocGas(size), "memory allocation")
	}
}

func (alloc *Allocator) AllocateString(size int64) {
	alloc.Allocate(overflow.Addp(allocString, overflow.Mulp(allocStringByte, size)))
}

func (alloc *Allocator) AllocatePointer() {
	alloc.Allocate(allocPointer)
}

// arrayItemAllocSize is the per-element allocation cost of a fixed-size array
// of element type et, matching newArrayValue's dispatch: byte arrays back
// onto AllocateDataArray (1 byte/elem), everything else onto AllocateListArray
// (allocArrayItem/elem). Kept here next to that dispatch so the preprocessor's
// checkArrayAllocFits guard can't silently drift from the allocator.
func arrayItemAllocSize(et Type) int64 {
	if et.Kind() == Uint8Kind {
		return 1
	}
	return allocArrayItem
}

func (alloc *Allocator) AllocateDataArray(size int64) {
	alloc.Allocate(allocMustFit(overflow.Add(allocArray, size)))
}

func (alloc *Allocator) AllocateListArray(items int64) {
	alloc.Allocate(allocMustFit(overflow.Add(allocArray, allocMustFit(overflow.Mul(allocArrayItem, items)))))
}

func (alloc *Allocator) AllocateSlice() {
	alloc.Allocate(allocSlice)
}

// NOTE: fields must be allocated separately.
func (alloc *Allocator) AllocateStruct() {
	alloc.Allocate(allocStruct)
}

func (alloc *Allocator) AllocateStructFields(fields int64) {
	alloc.Allocate(overflow.Mulp(allocStructField, fields))
}

func (alloc *Allocator) AllocateFunc() {
	alloc.Allocate(allocFunc)
}

func (alloc *Allocator) AllocateMap() {
	// Only the map header is charged; items are charged on insertion via
	// AllocateMapItem. The make() size hint is intentionally ignored — see
	// the make() map case in uverse.go.
	alloc.Allocate(allocMap)
}

func (alloc *Allocator) AllocateMapItem() {
	alloc.Allocate(allocMapItem)
}

func (alloc *Allocator) AllocateBoundMethod() {
	alloc.Allocate(allocBoundMethod)
}

func (alloc *Allocator) AllocatePackageValue() {
	alloc.Allocate(allocPackage)
}

func (alloc *Allocator) AllocateDefer(args int64) {
	alloc.Allocate(overflow.Addp(allocDefer, overflow.Mulp(allocTypedValue, args)))
}

func (alloc *Allocator) AllocateBlock(items int64) {
	alloc.Allocate(overflow.Addp(allocBlock, overflow.Mulp(allocBlockItem, items)))
}

func (alloc *Allocator) AllocateBlockItems(items int64) {
	alloc.Allocate(overflow.Mulp(allocBlockItem, items))
}

/* NOTE: Not used, account for with AllocatePointer.
func (alloc *Allocator) AllocateDataByte() {
	alloc.Allocate(allocDataByte)
}
*/

func (alloc *Allocator) AllocateType() {
	alloc.Allocate(allocType)
}

func (alloc *Allocator) AllocateHeapItem() {
	alloc.Allocate(allocHeapItem)
}

//----------------------------------------
// constructor utilities.

// checkConstructionTime panics if asked to construct a /r/-declared
// type when the executing realm is different. Enforces the
// "storage = authority" rule: every meaningfully-constructed
// /r/-typed object must originate inside its declaring realm.
//
// Fires at composite literals (doOpStructLit/ArrayLit/MapLit/SliceLit*)
// and the new()/make() uverse builtins; it also refuses an anonymous
// struct/array type holding a foreign one inline (checkBirth). Zero values
// for declarations, make, call result slots and missed reads of a map made
// outside the type's realm are checked by checkBirth (missedMapRead); a failed
// assertion's zero is dropped or bound (checkCopy).
//
// nil t skips the check (anonymous sub-allocations); alloc is assumed
// non-nil.
func (alloc *Allocator) checkConstructionTime(t Type) {
	if t == nil || alloc == nil {
		return
	}
	pid := constructionRealmID(t)
	if pid.IsRealmPkg() && pid != alloc.currentRealmID {
		alloc.panicForeignAlloc(t)
	}
	alloc.checkBirth(t)
}

// constructionRealmID returns the realm that owns a newly built value of t,
// or zero. An unnamed all-exported struct belongs to no realm — it is the
// same type everywhere — so only its fields can carry one (see checkBirth).
func constructionRealmID(t Type) PkgID {
	if st, ok := unwrapPointerType(t).(*StructType); ok && !realmOwnsStruct(st) {
		return PkgID{}
	}
	return getDeclaredPkgID(t)
}

// allocPkgID returns the PkgID stamped on non-realm-typed allocations and
// matched by scratchOwn: the current realm, zero under view-only code, whose
// fresh values any receiver may write.
func (alloc *Allocator) allocPkgID() PkgID {
	if alloc == nil {
		return PkgID{}
	}
	return alloc.currentRealmID
}

// stampCopyOwner stamps a copy of t: the declaring realm for a named type,
// and for an exempt unnamed struct the realm the copy is made for.
func (alloc *Allocator) stampCopyOwner(oi *ObjectInfo, t Type) {
	if st, ok := unwrapPointerType(t).(*StructType); ok && !realmOwnsStruct(st) {
		if alloc != nil { // nil alloc: no realm context to stamp
			oi.SetPkgID(alloc.allocPkgID())
		}
		return
	}
	if pid := getDeclaredPkgID(t); pid.IsRealmPkg() {
		oi.SetPkgID(pid)
	}
}

// checkBirth panics if a zero value of t, built here, would hold inline a
// struct or array value whose type another realm declares. alloc nil: no check.
func (alloc *Allocator) checkBirth(t Type) {
	if alloc == nil {
		return
	}
	if rid, ok := alloc.holdRealm(); ok {
		if ft := firstForeignHeld(t, rid); ft != nil {
			alloc.panicForeignAlloc(ft)
		}
	}
}

// holdRealm returns the realm whose struct/array values may be born or copied
// here: the current realm, else (view-only) the realm current on entry; ok is
// false with no realm at all (tooling, package main, /p/ tests).
func (alloc *Allocator) holdRealm() (rid PkgID, ok bool) {
	if alloc == nil {
		return PkgID{}, false
	}
	if !alloc.currentRealmID.IsZero() {
		return alloc.currentRealmID, true
	}
	return alloc.viewHoldID, !alloc.viewHoldID.IsZero()
}

// stripHold is the realm a copied or handed-over function value is judged
// against: the handing-over realm in popCopyArgs, else holdRealm.
func (alloc *Allocator) stripHold() PkgID {
	if alloc.handOver {
		return alloc.handHold
	}
	rid, _ := alloc.holdRealm()
	return rid
}

// stripMaker returns tv, or a copy with no maker when tv is a non-crossing
// function value whose maker is a realm other than hold. A stored value is
// judged by its ObjectID and type, so loading it changes nothing.
func (alloc *Allocator) stripMaker(tv TypedValue, hold PkgID) TypedValue {
	var maker PkgID
	switch cv := tv.V.(type) {
	case *FuncValue:
		maker = cv.ObjectInfo.ID.PkgID
	case *BoundMethodValue:
		maker = cv.ObjectInfo.ID.PkgID
	case RefValue:
		if tv.T == nil || tv.T.Kind() != FuncKind {
			return tv
		}
		maker = cv.ObjectID.PkgID
	default:
		return tv
	}
	if !maker.IsRealmPkg() || maker == hold {
		return tv
	}
	ft, ok := baseOf(tv.T).(*FuncType)
	if !ok || ft.IsCrossing() {
		return tv
	}
	if ref, isRef := tv.V.(RefValue); isRef {
		oo := Object(nil)
		if alloc.store != nil {
			oo = alloc.store.GetObjectSafe(ref.ObjectID)
		}
		if oo == nil {
			return tv
		}
		tv.V = oo
	}
	switch cv := tv.V.(type) {
	case *FuncValue:
		alloc.AllocateFunc()
		cp := *cv
		cp.ObjectInfo = ObjectInfo{v3Epoch: alloc.v3Epoch}
		tv.V = &cp
	case *BoundMethodValue:
		alloc.AllocateBoundMethod()
		cp := *cv
		// Stamp with viewOnlyPkgID and scratch 0: stripped method values must
		// always be treated as madeElsewhere (even in read-only stretches) and
		// must never be silently adopted into another realm's PkgID on finalize.
		cp.ObjectInfo = ObjectInfo{v3Epoch: alloc.v3Epoch, v3ScopedBMV: cv.v3ScopedBMV}
		cp.ObjectInfo.SetPkgID(viewOnlyPkgID)
		tv.V = &cp
	}
	return tv
}

// stripDeep is stripMaker reaching into struct and array values held by
// value; a container with a stripped element is rebuilt, the rest shared.
func (alloc *Allocator) stripDeep(tv TypedValue, hold PkgID) TypedValue {
	switch cv := tv.V.(type) {
	case *FuncValue, *BoundMethodValue:
		return alloc.stripMaker(tv, hold)
	case RefValue:
		switch k := tv.T.Kind(); {
		case k == FuncKind:
			return alloc.stripMaker(tv, hold)
		case (k == StructKind || k == ArrayKind) && holdsFuncByValue(tv.T) && alloc.store != nil:
			oo := alloc.store.GetObjectSafe(cv.ObjectID)
			if oo == nil {
				return tv
			}
			tv.V = oo
			if out := alloc.stripDeep(tv, hold); out.V != tv.V {
				return out
			}
			tv.V = cv
		}
	case *StructValue:
		if !holdsFuncByValue(tv.T) {
			return tv
		}
		if fields, ok := alloc.stripList(cv.Fields, hold); ok {
			alloc.AllocateStructFields(int64(len(fields)))
			sv := alloc.NewStruct(tv.T, fields)
			alloc.PopAnchor()
			alloc.stampCopyOwner(&sv.ObjectInfo, tv.T)
			tv.V = sv
		}
	case *ArrayValue:
		if cv.Data != nil || !holdsFuncByValue(tv.T) {
			return tv
		}
		if list, ok := alloc.stripList(cv.List, hold); ok {
			alloc.AllocateListArray(int64(len(list)))
			av := &ArrayValue{List: list}
			alloc.stampPkgID(&av.ObjectInfo, tv.T)
			alloc.PopAnchor()
			tv.V = av
		}
	}
	return tv
}

// stripList returns a fresh list with each element stripDeep'd, anchored
// until the caller pops it, or ok false when no element changes.
func (alloc *Allocator) stripList(list []TypedValue, hold PkgID) (out []TypedValue, ok bool) {
	for i := range list {
		nv := alloc.stripDeep(list[i], hold)
		if nv.V == list[i].V {
			continue
		}
		if out == nil {
			out = make([]TypedValue, len(list))
			copy(out, list)
			alloc.PushAnchor(out)
		}
		out[i] = nv
	}
	return out, out != nil
}

// holdsFuncByValue reports whether a value of type t can hold a function
// value inline: t is a func or interface type, or a struct or array of one.
func holdsFuncByValue(t Type) bool {
	switch tt := t.(type) {
	case nil:
		return false
	case *DeclaredType:
		return tt.funcHold.get(func() bool { return holdsFuncByValue(tt.Base) })
	case *StructType:
		return tt.funcHold.get(func() bool {
			for _, f := range tt.Fields {
				if holdsFuncByValue(f.Type) {
					return true
				}
			}
			return false
		})
	case *ArrayType:
		return tt.funcHold.get(func() bool { return tt.Len > 0 && holdsFuncByValue(tt.Elt) })
	}
	switch baseOf(t).(type) {
	case *FuncType, *InterfaceType:
		return true
	}
	return false
}

// funcHoldCache memoizes holdsFuncByValue on the type itself, so it is freed
// with the type; atomic since queries share types. 0: unknown, 1: no, 2: yes.
type funcHoldCache struct{ v uint32 }

func (c *funcHoldCache) get(compute func() bool) bool {
	if v := atomic.LoadUint32(&c.v); v != 0 {
		return v == 2
	}
	hf := compute()
	v := uint32(1)
	if hf {
		v = 2
	}
	atomic.StoreUint32(&c.v, v)
	return hf
}

// refusedCopy returns the foreign type that makes a copy of t refused here,
// or nil if the copy is allowed.
func (alloc *Allocator) refusedCopy(t Type) Type {
	rid, ok := alloc.holdRealm()
	if !ok || t == nil {
		return nil
	}
	switch baseOf(t).(type) {
	case *StructType, *ArrayType:
		return firstForeignHeld(t, rid)
	}
	return nil
}

// checkCopy panics if a copy of a value of type t, made here, would hold
// inline a struct or array value whose type another realm declares: such a
// value lives only in its realm, which others reach by pointer.
func (alloc *Allocator) checkCopy(t Type) {
	ft := alloc.refusedCopy(t)
	if ft == nil {
		return
	}
	var path string
	switch ft := ft.(type) {
	case *DeclaredType:
		path = ft.PkgPath
	case *StructType:
		path = ft.PkgPath
	}
	panic(copyRefusalError(fmt.Sprintf("cannot copy %s outside realm %s (use a pointer)", ft.String(), path)))
}

// copyRefusalError is checkCopy's panic; Machine.runOnce turns it into a gno
// exception that recover() and revive() catch, like other run-time refusals.
type copyRefusalError string

func (r copyRefusalError) Error() string  { return string(r) }
func (r copyRefusalError) String() string { return string(r) }

func (alloc *Allocator) panicForeignAlloc(t Type) {
	if st, ok := t.(*StructType); ok { // unnamed: say whose it is
		panic(fmt.Sprintf(
			"cannot allocate %s (declared in %s) in realm %s",
			t.String(), st.PkgPath, alloc.currentRealmPath,
		))
	}
	panic(fmt.Sprintf(
		"cannot allocate %s in realm %s",
		t.String(), alloc.currentRealmPath,
	))
}

// firstForeignHeld returns the first type t holds inline that a realm other
// than rid declares; nil if none. Pointers, slices, maps and interfaces hold
// nothing inline.
func firstForeignHeld(t Type, rid PkgID) Type {
	for _, hr := range heldRealmsOf(t) {
		if hr.pid != rid {
			return hr.typ
		}
	}
	return nil
}

// heldRealmsOf returns, one entry per realm, the realm-declared struct/array
// types t holds by value. Cached on t like typeid (types are immutable after
// preprocess); an empty answer is cached as a non-nil empty slice, or a type
// holding no realm would be walked again on every check.
func heldRealmsOf(t Type) []heldRealm {
	switch tt := t.(type) {
	case *DeclaredType:
		return cachedHeldRealms(&tt.heldRealms, tt)
	case *StructType:
		return cachedHeldRealms(&tt.heldRealms, tt)
	case *ArrayType:
		return cachedHeldRealms(&tt.heldRealms, tt)
	}
	return nil
}

// heldRealmsCache holds a *[]heldRealm, read and written atomically since
// queries run in parallel on shared types; a plain pointer so types stay
// copyable. Two first callers may both compute; the answer is the same.
type heldRealmsCache struct{ p unsafe.Pointer }

func cachedHeldRealms(c *heldRealmsCache, t Type) []heldRealm {
	if p := atomic.LoadPointer(&c.p); p != nil {
		return *(*[]heldRealm)(p)
	}
	h := computeHeldRealms(t)
	atomic.StorePointer(&c.p, unsafe.Pointer(&h))
	return h
}

// Returns a non-nil slice in every case, so the result is always cacheable.
// Children are resolved through the cache, so each type is visited once.
func computeHeldRealms(t Type) []heldRealm {
	switch tt := t.(type) {
	case *DeclaredType:
		switch tt.Base.(type) {
		case *StructType, *ArrayType:
		default:
			return []heldRealm{}
		}
		out := []heldRealm{}
		if pid := tt.GetPkgID(); pid.IsRealmPkg() {
			out = append(out, heldRealm{pid, tt})
		}
		return mergeHeldRealms(out, heldRealmsOf(tt.Base))
	case *StructType:
		out := []heldRealm{}
		if realmOwnsStruct(tt) {
			if pid := tt.GetPkgID(); pid.IsRealmPkg() {
				out = append(out, heldRealm{pid, tt})
			}
		}
		for _, f := range tt.Fields {
			out = mergeHeldRealms(out, heldRealmsOf(f.Type))
		}
		return out
	case *ArrayType:
		if tt.Len == 0 {
			return []heldRealm{}
		}
		return mergeHeldRealms([]heldRealm{}, heldRealmsOf(tt.Elt))
	}
	return []heldRealm{}
}

// realmOwnsStruct reports whether an unnamed struct is a value a realm owns:
// only unexported fields tie it to its package; an all-exported one is the
// same type everywhere (same TypeID) and holds no realm of its own.
func realmOwnsStruct(st *StructType) bool {
	return FieldTypeList(st.Fields).HasUnexported()
}

// mergeHeldRealms appends src entries whose realm is not already in dst,
// keeping the first type seen per realm.
func mergeHeldRealms(dst, src []heldRealm) []heldRealm {
merge:
	for _, hr := range src {
		for _, d := range dst {
			if d.pid == hr.pid {
				continue merge
			}
		}
		dst = append(dst, hr)
	}
	return dst
}

// checkedDefaultTypedValue is defaultTypedValue plus checkBirth, for places the
// current realm can keep: var declarations (doOpValueDecl), call result slots
// (doOpCall) and keyed slice-literal zero-fill (doOpSliceLit2).
func checkedDefaultTypedValue(alloc *Allocator, t Type) TypedValue {
	alloc.checkBirth(t)
	return defaultTypedValue(alloc, t)
}

// nilMapOwner returns the realm whose package variable, or realm-declared
// struct's field, x names; zero for any other place (a local, a call result).
// A nil map there has that realm as owner for a missed read.
func nilMapOwner(store Store, last BlockNode, x Expr) PkgID {
	switch x := x.(type) {
	case *NameExpr:
		if x.Path.Type == VPBlock {
			if pn, ok := last.GetBlockNodeForPath(store, x.Path).(*PackageNode); ok {
				return PkgIDFromPkgPath(pn.PkgPath)
			}
		}
	case *SelectorExpr:
		switch x.Path.Type {
		case VPBlock:
			switch px := x.X.(type) {
			case *NameExpr:
				if pp, ok := px.GetAttribute(ATTR_PACKAGE_PATH).(string); ok {
					return PkgIDFromPkgPath(pp)
				}
			case *ConstExpr:
				if pv, ok := px.V.(*PackageValue); ok {
					return PkgIDFromPkgPath(pv.PkgPath)
				}
			}
		case VPField, VPDerefField:
			t := evalStaticTypeOf(store, last, x.X)
			if pt, ok := baseOf(t).(*PointerType); ok {
				t = pt.Elt
			}
			if dt, ok := t.(*DeclaredType); ok {
				return dt.GetPkgID()
			}
		}
	}
	return PkgID{}
}

// missedMapRead is the zero value of vt a missed read of a map of realm owner
// yields: the map's own default when owner declares what vt holds, else a value
// born here (checkBirth).
func (alloc *Allocator) missedMapRead(owner PkgID, vt Type) TypedValue {
	if !owner.IsRealmPkg() || firstForeignHeld(vt, owner) != nil {
		alloc.checkBirth(vt)
	}
	return defaultTypedValue(alloc, vt)
}

// stampPkgID stamps PkgID on the given ObjectInfo. If t has a
// /r/-declared PkgID (named struct types and pointers/declared types
// wrapping them), stamp with the type's declared realm; otherwise
// stamp with alloc.currentRealmID.
//
// Type-driven stamping makes "/r/realmA-typed values live in
// /r/realmA" strictly true: a zero-value default like `var X
// atype.RealmObject` in /r/bvar stamps the StructValue with /r/atype,
// not /r/bvar. Field writes from /r/bvar are then blocked by
// DidUpdate.
//
// Wrappers (HeapItemValue, Block, BoundMethodValue, FuncValue
// closures) and anonymous composites (anonymous arrays/maps, slice
// backing arrays) pass nil and stamp with currentRealmID — they are
// storage slots / lexical scopes owned by the executing realm, not
// data of a particular type.
func (alloc *Allocator) stampPkgID(oi *ObjectInfo, t Type) {
	if alloc != nil {
		oi.scratch = alloc.scratch
		oi.v3Epoch = alloc.v3Epoch
	}
	if pid := getDeclaredPkgID(t); pid.IsRealmPkg() {
		oi.SetPkgID(pid)
		return
	}
	if alloc == nil {
		// No executing realm: leave PkgID zero (== a zero currentRealmID).
		return
	}
	oi.SetPkgID(alloc.allocPkgID())
}

// unbindReadOnly gives a method value bound in a read-only stretch no binder,
// like a closure made there: it runs only in that stretch (oi.scratch). One
// bound by view-only code acts for no realm anywhere.
func (alloc *Allocator) unbindReadOnly(oi *ObjectInfo) {
	if alloc == nil || alloc.scratch == 0 {
		return
	}
	if alloc.currentRealmID.IsZero() {
		oi.SetPkgID(viewOnlyPkgID)
	} else {
		oi.SetPkgID(PkgID{})
	}
}

func (alloc *Allocator) NewString(s string) StringValue {
	alloc.AllocateString(int64(len(s)))
	return StringValue(s)
}

func (alloc *Allocator) NewListArray(t Type, n int) *ArrayValue {
	if n < 0 {
		panic(&Exception{Value: typedRuntimeError("len out of range")})
	}
	alloc.AllocateListArray(int64(n))
	av := &ArrayValue{
		List: make([]TypedValue, n),
	}
	alloc.stampPkgID(&av.ObjectInfo, t)
	return av
}

func (alloc *Allocator) NewListArray2(t Type, l, c int) *ArrayValue {
	if l < 0 || c < 0 {
		panic(&Exception{Value: typedRuntimeError("len or cap out of range")})
	}

	if c < l {
		panic(&Exception{Value: typedRuntimeError("length and capacity swapped")})
	}

	alloc.AllocateListArray(int64(c))
	av := &ArrayValue{
		List: make([]TypedValue, l, c),
	}
	alloc.stampPkgID(&av.ObjectInfo, t)
	return av
}

func (alloc *Allocator) NewDataArray(t Type, n int) *ArrayValue {
	if n < 0 {
		panic(&Exception{Value: typedRuntimeError("len out of range")})
	}

	alloc.AllocateDataArray(int64(n))
	av := &ArrayValue{
		Data: make([]byte, n),
	}
	alloc.stampPkgID(&av.ObjectInfo, t)
	return av
}

func (alloc *Allocator) NewArrayFromData(t Type, data []byte) *ArrayValue {
	av := alloc.NewDataArray(t, len(data))
	copy(av.Data, data)
	return av
}

func (alloc *Allocator) NewSlice(base Value, offset, length, maxcap int) *SliceValue {
	alloc.AllocateSlice()
	return &SliceValue{
		Base:   base,
		Offset: offset,
		Length: length,
		Maxcap: maxcap,
	}
}

// NewSliceFromList allocates a new slice with the underlying array value
// populated from `list`. This should not be called from areas in the codebase
// that are doing allocations with potentially large user provided values, e.g.
// `make()` and `append()`. Using `Alloc.NewListArray` can be used is most cases
// to allocate the space for the `TypedValue` list before doing the allocation
// in the go runtime -- see the `make()` code in uverse.go.
// NOTE: cap(list) is propagated directly into the Gno SliceValue.Maxcap.
// Callers must ensure cap(list) == len(list) to produce deterministic results
// across Go versions (Go's append growth strategy is unspecified).
// SliceValue is not an Object (no ObjectInfo); only the inner ArrayValue
// (Base) gets PkgID stamped — at currentRealmID since slices/arrays are
// anonymous composites.
func (alloc *Allocator) NewSliceFromList(list []TypedValue) *SliceValue {
	alloc.AllocateSlice()
	alloc.AllocateListArray(int64(cap(list)))
	fullList := list[:cap(list)]
	base := &ArrayValue{
		List: fullList,
	}
	alloc.stampPkgID(&base.ObjectInfo, nil)
	return &SliceValue{
		Base:   base,
		Offset: 0,
		Length: len(list),
		Maxcap: cap(list),
	}
}

// NewSliceFromData allocates a new slice with the underlying data array
// value populated from `data`. See the doc for `NewSliceFromList` for
// correct usage notes.
func (alloc *Allocator) NewSliceFromData(data []byte) *SliceValue {
	alloc.AllocateSlice()
	alloc.AllocateDataArray(int64(cap(data)))
	fullData := data[:cap(data)]
	base := &ArrayValue{
		Data: fullData,
	}
	alloc.stampPkgID(&base.ObjectInfo, nil)
	return &SliceValue{
		Base:   base,
		Offset: 0,
		Length: len(data),
		Maxcap: cap(data),
	}
}

// NOTE: fields must be allocated (e.g. from NewStructFields)
func (alloc *Allocator) NewStruct(t Type, fields []TypedValue) *StructValue {
	alloc.AllocateStruct()
	sv := &StructValue{
		Fields: fields,
	}
	alloc.stampPkgID(&sv.ObjectInfo, t)
	return sv
}

func (alloc *Allocator) NewStructFields(fields int) []TypedValue {
	alloc.AllocateStructFields(int64(fields))
	return make([]TypedValue, fields)
}

// NOTE: fields will be allocated.
func (alloc *Allocator) NewStructWithFields(t Type, fields ...TypedValue) *StructValue {
	tvs := alloc.NewStructFields(len(fields))
	copy(tvs, fields)
	return alloc.NewStruct(t, tvs)
}

func (alloc *Allocator) NewMap(t Type) *MapValue {
	alloc.AllocateMap()
	mv := &MapValue{}
	mv.MakeMap()
	alloc.stampPkgID(&mv.ObjectInfo, t)
	return mv
}

// Only used for constructing the main package. Both the PackageValue
// and its top-level Block share the package's own PkgID — they live
// in the package's authority.
func (alloc *Allocator) NewPackageValue(pn *PackageNode) *PackageValue {
	alloc.AllocatePackageValue()
	alloc.AllocateBlock(int64(pn.GetNumNames()))
	pkgID := pn.GetPkgID()
	blk := &Block{
		Source: pn,
	}
	blk.ObjectInfo.SetPkgID(pkgID)
	pv := &PackageValue{
		Block:      blk,
		PkgName:    pn.PkgName,
		PkgPath:    pn.PkgPath,
		PkgID:      pkgID,
		FNames:     nil,
		FBlocks:    nil,
		fBlocksMap: make(map[string]*Block),
	}
	pv.ObjectInfo.SetPkgID(pkgID)

	return pv
}

// NewBlock allocates a fresh Block. Blocks belong to the executing
// package's realm (currentRealmID), since a Block represents a
// lexical scope inside that realm's running code.
//
// NOTE: internal uses of Block that don't escape should use
// [Machine.acquireBlock].
func (alloc *Allocator) NewBlock(source BlockNode, parent *Block) *Block {
	alloc.AllocateBlock(int64(source.GetNumNames()))
	return NewBlock(alloc, source, parent)
}

// newPooledBlock allocates a block for Machine.acquireBlock's pool (the miss
// path), over-sizing its Values capacity to blockPoolValueCap so it can later
// be recycled for most block sizes without a too-small miss. It charges
// allocation gas for that actual capacity (see below); the per-acquire setup
// CPU is charged by acquireBlock's OpCPUAcquireBlock.
func (alloc *Allocator) newPooledBlock(source BlockNode, parent *Block) *Block {
	// Charge for the memory actually allocated: a pooled block's Values is
	// sized to blockPoolValueCap, so a small block costs the same malloc as
	// a 14-slot one (that is what is allocated under the hood).
	items := max(int(source.GetNumNames()), blockPoolValueCap)
	alloc.AllocateBlock(int64(items))
	return newBlockWithValueCap(alloc, source, parent, blockPoolValueCap)
}

func (alloc *Allocator) NewType(t Type) Type {
	alloc.AllocateType()
	return t
}

func (alloc *Allocator) NewHeapItem(t Type, tv TypedValue) *HeapItemValue {
	alloc.AllocateHeapItem()
	hiv := &HeapItemValue{Value: tv}
	// Pass nil: HIV is a storage slot wrapping a value; stamp with the
	// executing realm so the declaring scope can reassign its own var.
	// The wrapped value carries its own (potentially foreign-realm)
	// stamp, which gates field-level writes via DidUpdate(po=value).
	alloc.stampPkgID(&hiv.ObjectInfo, nil)
	return hiv
}

// -----------------------------------------------
// Utilities for obtaining shallow size

func (pv *PackageValue) GetShallowSize() int64 {
	// .uverse is preloaded
	if pv.PkgPath == ".uverse" {
		return 0
	}

	return allocPackage
}

func (b *Block) GetShallowSize() int64 {
	// .uverse is preloaded, its descendants will also
	// be skipped.
	if pn, ok := b.Source.(*PackageNode); ok {
		if pn.PkgPath == ".uverse" {
			return 0
		}
	}

	var ss int64
	// RefNode is not value, put it here
	// for convinence
	if _, ok := b.Source.(RefNode); ok {
		ss += allocRefNode
	}

	// Charge by capacity, not length: the block retains its whole backing
	// array, and the pool deliberately over-sizes it to blockPoolValueCap.
	// Every path that sets this capacity is deterministic — make() with an
	// explicit cap in newBlockWithValueCap, our own doubling in
	// growBlockValues, and the exact re-slice in Machine.releaseBlock.
	ss += allocBlock + allocBlockItem*int64(cap(b.Values))

	return ss
}

func (av *ArrayValue) GetShallowSize() int64 {
	if av.Data != nil {
		return allocArray + int64(len(av.Data))
	} else {
		return allocArray + int64(len(av.List)*allocArrayItem)
	}
}

func (sv *StructValue) GetShallowSize() int64 {
	return allocStruct + int64(len(sv.Fields))*allocStructField
}

func (mv *MapValue) GetShallowSize() int64 {
	return allocMap + allocMapItem*int64(mv.GetLength())
}

func (bmv *BoundMethodValue) GetShallowSize() int64 {
	// skip .uverse (Func == nil for an unresolved lazy interface bind)
	if bmv.Func != nil && bmv.Func.PkgPath == ".uverse" {
		return 0
	}
	return allocBoundMethod
}

func (hiv *HeapItemValue) GetShallowSize() int64 {
	return allocHeapItem
}

func (rv RefValue) GetShallowSize() int64 {
	return allocRefValue
}

func (pv PointerValue) GetShallowSize() int64 {
	return allocPointer
}

func (sv *SliceValue) GetShallowSize() int64 {
	return allocSlice
}

func (fv *FuncValue) GetShallowSize() int64 {
	if fv.PkgPath == ".uverse" {
		return 0
	}

	var ss int64
	ss = allocFunc
	// RefNode is not value, put it here
	// for convinence
	if _, ok := fv.Source.(RefNode); ok {
		ss += allocRefNode
	}

	return ss
}

func (sv StringValue) GetShallowSize() int64 {
	return allocString + allocStringByte*int64(len(sv))
}

func (biv BigintValue) GetShallowSize() int64 {
	return allocBigint
}

func (bdv BigdecValue) GetShallowSize() int64 {
	return allocBigdec
}

func (dbv DataByteValue) GetShallowSize() int64 {
	return allocDataByte
}

// Do not count during recalculation,
// as the type should  pre-exist.
func (tv TypeValue) GetShallowSize() int64 {
	return 0
}

// internalRefSize computes the allocation size for RefValue slots stored
// within an object's amino-serialized form. During copyValueWithRefs, child
// Objects are replaced with RefValue{ObjectID, Hash} placeholders. These
// RefValue slots are not counted by GetShallowSize (which only counts the
// object's own structure), so we must account for them here to keep the
// allocator consistent with the store's memory usage.
func internalRefSize(val Value) int64 {
	var size int64
	switch v := val.(type) {
	case *PackageValue:
		if _, ok := v.Block.(RefValue); ok {
			size += allocRefValue // .Block ref
		}
		// include RefValue size
		for _, fb := range v.FBlocks {
			if _, ok := fb.(RefValue); !ok {
				continue
			}
			size += allocRefValue
		}
	case *Block:
		for _, v := range v.Values {
			if _, ok := v.V.(RefValue); ok {
				size += allocRefValue
			}
		}
		if _, ok := v.Parent.(RefValue); ok {
			size += allocRefValue
		}
	case *ArrayValue:
		if v.Data == nil {
			for _, tv := range v.List {
				if _, ok := tv.V.(RefValue); ok {
					size += allocRefValue
				}
			}
		}
	case *StructValue:
		for _, tv := range v.Fields {
			if _, ok := tv.V.(RefValue); ok {
				size += allocRefValue
			}
		}
	case *MapValue:
		for cur := v.List.Head; cur != nil; cur = cur.Next {
			if _, ok := cur.Key.V.(RefValue); ok {
				size += allocRefValue
			}
			if _, ok := cur.Value.V.(RefValue); ok {
				size += allocRefValue
			}
		}
	case *BoundMethodValue:
		if _, ok := v.Receiver.V.(RefValue); ok {
			size += allocRefValue
		}
	case *HeapItemValue:
		if _, ok := v.Value.V.(RefValue); ok {
			size += allocRefValue
		}
	case RefValue:
		// do nothing
	case *PointerValue:
		if _, ok := v.Base.(RefValue); ok {
			size += allocRefValue
		}
	case *SliceValue:
		if _, ok := v.Base.(RefValue); ok {
			size += allocRefValue
		}
	case *FuncValue:
		for _, tv := range v.Captures {
			if _, ok := tv.V.(RefValue); ok {
				size += allocRefValue
			}
		}
		if _, ok := v.Parent.(RefValue); ok {
			size += allocRefValue
		}
	case StringValue:
		// do nothing
	case BigintValue:
		// do nothing
	case BigdecValue:
		// do nothing
	case DataByteValue:
		// do nothing
	case TypeValue:
		// do nothing
	default:
		panic(fmt.Sprintf(
			"unexpected type %T",
			val,
		))
	}
	return size
}
