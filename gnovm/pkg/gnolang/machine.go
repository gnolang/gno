package gnolang

import (
	"container/heap"
	"fmt"
	"io"
	"math"
	"math/big"
	"path"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	bm "github.com/gnolang/gno/gnovm/pkg/benchops"
	"github.com/gnolang/gno/gnovm/pkg/gnomod"
	"github.com/gnolang/gno/tm2/pkg/errors"
	"github.com/gnolang/gno/tm2/pkg/overflow"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store"
)

//----------------------------------------
// Machine

type Machine struct {
	// State
	Ops       []Op          // main operations
	Values    []TypedValue  // buffer of values to be operated on
	Exprs     []Expr        // pending expressions
	Stmts     []Stmt        // pending statements
	Blocks    []*Block      // block (scope) stack
	Frames    []Frame       // func call stack
	Package   *PackageValue // active package
	Realm     *Realm        // active realm
	viewOnly  bool          // no realm's stored objects may be written; implies Realm == nil
	viewRealm *Realm        // realm whose code runs read-only (constructs its objects)
	viewS3    bool          // read-only stretch entered by a by-value call (own unsaved objects stay writable)
	libMemo   struct {      // last foreignLib answer
		fv        *FuncValue
		root      string
		caller    string
		enclosing string
		test      bool
		iface     bool
		foreign   bool
	}
	Alloc         *Allocator // memory allocations
	Exception     *Exception // last exception
	NumResults    int        // number of results returned
	Cycles        int64      // number of "cpu" cycles
	GCCycle       int64      // number of "gc" cycles
	Stage         Stage      // pre for static eval, add for package init, run otherwise
	addPkgID      PkgID      // package currently being added/initialized in StageAdd
	ReviveEnabled bool       // true if revive() enabled (only in testing mode for now)
	TestMode      bool       // true under the test runner; enables test-file import trust
	Lastline      int        // the line the VM is currently executing

	Debugger Debugger

	// blockPool holds dead runtime blocks recycled by acquireBlock /
	// releaseBlock to relieve Go GC pressure; see releaseBlock for the
	// conditions under which a block may be pooled. Allocator (gas)
	// accounting is unaffected by pooling.
	blockPool []*Block

	// curCrossing is the active crossing call. Not stored: a reloaded value
	// comes back with nil.
	curCrossing *crossingCall
	lends       map[*FuncValue]*lendTag // loans of literals written in place (legacy 0.9)

	// crossOwners records the Interrealm v3 Crossing Stamp owner for fresh
	// (unreal) objects that crossed a realm boundary during this tx. Kept off
	// ObjectInfo.ID.PkgID so FinalizeRealmTransaction and AppHash are unaffected.
	crossOwners  map[Object]PkgID
	v3ReadOnly   bool   // Interrealm v3 D1: true while a v3ModeRO body runs
	v3StoredOnly bool   // true while a 0.9 plain-interface call in a 0.10 realm allows fresh writes (with R2.5 taint)
	v3Epoch      uint32 // Interrealm v3 D1: epoch of the active v3ReadOnly stretch

	// Configuration
	Output   io.Writer
	Store    Store
	Context  any
	GasMeter store.GasMeter
	// BoundedPanicRender gates makeUnhandledPanicError to use the
	// bounded printer (see bounded_strings.go). True on validator-
	// side Machines; false for filetests, REPL, etc.
	BoundedPanicRender bool
}

// NewMachine initializes a new gno virtual machine, acting as a shorthand
// for [NewMachineWithOptions], setting the given options PkgPath and Store.
//
// The machine will run on the package at the given path, which will be
// retrieved through the given store. If it is not set, the machine has no
// active package, and one must be set prior to usage.
//
// Like for [NewMachineWithOptions], Machines initialized through this
// constructor must be finalized with [Machine.Release].
func NewMachine(pkgPath string, store Store) *Machine {
	return NewMachineWithOptions(
		MachineOptions{
			PkgPath: pkgPath,
			Store:   store,
		},
	)
}

// MachineOptions is used to pass options to [NewMachineWithOptions].
type MachineOptions struct {
	// Active package of the given machine; must be set before execution.
	PkgPath       string
	Debug         bool
	Input         io.Reader // used for default debugger input only
	Output        io.Writer // default os.Stdout
	Store         Store     // default NewStore(Alloc, nil, nil)
	Context       any
	Alloc         *Allocator // or see MaxAllocBytes.
	MaxAllocBytes int64      // or 0 for no limit.
	GasMeter      store.GasMeter
	ReviveEnabled bool
	TestMode      bool // true under the test runner (gno test); never set on chain
	SkipPackage   bool // don't get/set package or realm.
	// BoundedPanicRender, when true, makes makeUnhandledPanicError use
	// the bounded printer (see bounded_strings.go) so adversarial
	// panic values (huge strings, deeply-nested composites, etc.)
	// produce output capped at BoundedRenderBytes rather than
	// allocating proportional to source size. Set true on every
	// validator-side Machine; default false preserves the existing
	// verbose render for filetests, REPL, and other trusted contexts.
	BoundedPanicRender bool
}

const (
	startingOpsCap    = 1024
	startingValuesCap = 512
	startingExprsCap  = 128
	startingStmtsCap  = 128
	startingBlocksCap = 64
	startingFramesCap = 32
)

// the machine constructor gets spammed
// this causes a significant part of the runtime and memory
// to be occupied by *Machine
// hence, this pool
var machinePool = sync.Pool{
	New: func() any {
		return &Machine{
			Ops:    make([]Op, 0, startingOpsCap),
			Values: make([]TypedValue, 0, startingValuesCap),
			Exprs:  make([]Expr, 0, startingExprsCap),
			Stmts:  make([]Stmt, 0, startingStmtsCap),
			Blocks: make([]*Block, 0, startingBlocksCap),
			Frames: make([]Frame, 0, startingFramesCap),
		}
	},
}

// NewMachineWithOptions initializes a new gno virtual machine with the given
// options.
//
// Machines initialized through this constructor must be finalized with
// [Machine.Release].
func NewMachineWithOptions(opts MachineOptions) *Machine {
	vmGasMeter := opts.GasMeter

	output := opts.Output
	if output == nil {
		output = io.Discard
	}
	alloc := opts.Alloc
	// isPreprocessing is true when this Machine inherits the per-tx
	// preprocess allocator from the store (i.e., it's a sub-Machine
	// spun up by Preprocess via NewMachine(pkg, store)). When true, the
	// post-claim SetGCFn / SetGasMeter setup below is skipped: the
	// preprocess allocator is pre-configured by the keeper with
	// gasMeter set and collect=nil (hard-cap, no GC retry).
	isPreprocessing := false
	if alloc == nil {
		// Sub-Machines via NewMachine(pkg, store) pass no Alloc opt.
		// Pick up the per-tx preprocess allocator from the store if
		// installed by the keeper (AddPackage / Run handlers).
		if opts.Store != nil {
			if pa := opts.Store.GetPreprocessAllocator(); pa != nil {
				alloc = pa
				isPreprocessing = true
				// Inherit the preprocess allocator's gas meter as the
				// sub-Machine's gas meter so CPU gas (m.incrCPU) and
				// alloc gas (alloc.Allocate's gasMeter charge) both
				// bill against the same tx gas budget.
				if vmGasMeter == nil {
					vmGasMeter = pa.GetGasMeter()
				}
			}
		}
		if alloc == nil {
			if opts.MaxAllocBytes > 0 {
				alloc = NewAllocator(opts.MaxAllocBytes)
			} else {
				// No budget specified: still need a real allocator so
				// PkgID stamping works. Use MaxInt64 as the "no budget
				// enforcement" sentinel.
				alloc = NewAllocator(math.MaxInt64)
			}
		}
	}
	if alloc == nil {
		panic("NewMachineWithOptions: alloc must be non-nil")
	}
	store := opts.Store
	if store == nil {
		// bare store, no stdlibs.
		store = NewStore(alloc, nil, nil)
	} else if store.GetAllocator() == nil {
		store.SetAllocator(alloc)
	}
	// Get machine from pool.
	mm := machinePool.Get().(*Machine)
	mm.Alloc = alloc
	// The message entry into a realm (main(cur realm)) is the tx's first
	// crossing call: give it a fresh marker.
	mm.curCrossing = &crossingCall{}
	alloc.store = store
	if !isPreprocessing {
		// Skip GC fn and gas-meter installation when the alloc is the
		// per-tx preprocess allocator inherited from the store: it's
		// pre-configured with gasMeter set and collect=nil intentionally
		// (hard-cap, no GC retry — see store.go preprocessAlloc).
		mm.Alloc.SetGCFn(func() (int64, bool) { return mm.GarbageCollect() })
		mm.Alloc.SetGasMeter(vmGasMeter)
	}
	mm.Output = output
	mm.Store = store
	mm.Context = opts.Context
	mm.GasMeter = vmGasMeter
	mm.Debugger.enabled = opts.Debug
	mm.Debugger.in = opts.Input
	mm.Debugger.out = output
	mm.ReviveEnabled = opts.ReviveEnabled
	mm.TestMode = opts.TestMode
	mm.BoundedPanicRender = opts.BoundedPanicRender
	// Maybe get/set package and realm.
	if !opts.SkipPackage && opts.PkgPath != "" {
		pv := (*PackageValue)(nil)
		pv = store.GetPackage(opts.PkgPath, false)
		if pv == nil {
			pkgName := defaultPkgName(opts.PkgPath)
			pn := NewPackageNode(pkgName, opts.PkgPath, &FileSet{})
			pv = pn.NewPackage(mm.Alloc)
			store.SetBlockNode(pn)
			store.SetCachePackage(pv)
		}
		mm.Package = pv
		if pv != nil {
			mm.SetActivePackage(pv)
		}
	}
	return mm
}

// Release resets some of the values of *Machine and puts back m into the
// machine pool; for this reason, Release() should be called as a finalizer,
// and m should not be used after this call. Only Machines initialized with this
// package's constructors should be released.
func (m *Machine) Release() {
	// here we zero in the values for the next user
	ops := m.Ops[:0:startingOpsCap]
	values := m.Values[:0:startingValuesCap]
	clear(ops[:startingOpsCap])
	clear(values[:startingValuesCap])

	// Preserve other stacks if they have sufficient capacity.
	var exprs []Expr
	if cap(m.Exprs) >= startingExprsCap {
		exprs = m.Exprs[:0:startingExprsCap]
		clear(exprs[:startingExprsCap])
	} else {
		exprs = make([]Expr, 0, startingExprsCap)
	}
	var stmts []Stmt
	if cap(m.Stmts) >= startingStmtsCap {
		stmts = m.Stmts[:0:startingStmtsCap]
		clear(stmts[:startingStmtsCap])
	} else {
		stmts = make([]Stmt, 0, startingStmtsCap)
	}
	var blocks []*Block
	if cap(m.Blocks) >= startingBlocksCap {
		blocks = m.Blocks[:0:startingBlocksCap]
		clear(blocks[:startingBlocksCap])
	} else {
		blocks = make([]*Block, 0, startingBlocksCap)
	}
	var frames []Frame
	if cap(m.Frames) >= startingFramesCap {
		frames = m.Frames[:0:startingFramesCap]
		clear(frames[:startingFramesCap])
	} else {
		frames = make([]Frame, 0, startingFramesCap)
	}

	*m = Machine{
		Ops:    ops,
		Values: values,
		Exprs:  exprs,
		Stmts:  stmts,
		Blocks: blocks,
		Frames: frames,
		// NOTE: ONLY copy values which are explicitly OK to copy and wouldn't
		// change gas values on a "warm" run. blockPool, for instance, should
		// not be copied.
	}
	machinePool.Put(m)
}

func (m *Machine) SetActivePackage(pv *PackageValue) {
	if err := m.CheckEmpty(); err != nil {
		panic(errors.Wrap(err, "set package when machine not empty"))
	}
	m.Package = pv
	m.setRealm(pv.GetRealm())
	m.Blocks = []*Block{
		pv.GetBlock(m.Store),
	}
}

// setRealm updates both m.Realm and m.Alloc.currentRealmID, keeping
// them in lock-step. Every m.Realm assignment must route through
// this helper so the allocator's currentRealmID stays accurate.
// Used by allocator constructors to stamp PkgID onto newly-allocated
// objects.
//
// Accepts nil — clears currentRealmID to PkgID{} which matches
// "no realm context."
// setViewOnly drops write authority: the code runs under no realm, with a
// fresh scratch number so method values bound here never match an enclosing
// stretch, while the write guard refuses every stored object instead of none.
func (m *Machine) setViewOnly() {
	hold, _ := m.Alloc.holdRealm()
	m.setRealm(nil)
	m.viewOnly = true
	m.Alloc.scratch = nextScratch()
	m.Alloc.viewHoldID = hold
}

// crossingCall marks one crossing call; a loan records the one it was made
// in. Two live calls never share one, and it is never stored, so no counter
// can wrap or differ between nodes. Non-zero size: Go may give zero-size
// values one address.
type crossingCall struct{ _ byte }

// setCrossing records the active crossing call on the machine.
func (m *Machine) setCrossing(c *crossingCall) {
	m.curCrossing = c
}

// actingRealm is the realm the running code acts for: m.Realm, or the realm
// of a read-only stretch, which may write the objects it made.
func (m *Machine) actingRealm() *Realm {
	if m.Realm == nil && m.viewOnly {
		return m.viewRealm
	}
	return m.Realm
}

// readOnlyOf reports whether m is running realm r's code read-only: called by
// value, or r entered without crossing. Such a frame is still r's code for cur purposes.
func (m *Machine) readOnlyOf(r *Realm) bool {
	return m.viewOnly && m.viewRealm != nil && r != nil && m.viewRealm.Path == r.Path
}

// enterReadOnly runs realm r's code entered without crossing: it writes no
// stored object and constructs objects owned by r. Objects allocated since
// the read-only stretch began (its scratch number, reset by any crossing call)
// are no realm's stored state yet, so code in the stretch may write them.
func (m *Machine) enterReadOnly(r *Realm) {
	m.enterReadOnlyMode(r, false)
}

// enterReadOnlyByS3 is enterReadOnly for a stretch entered by a by-value call:
// an object the read-only realm made and has not finalized is writable, and
// recorded; finalize refuses if it is then stored.
func (m *Machine) enterReadOnlyByS3(r *Realm) {
	m.enterReadOnlyMode(r, true)
}

func (m *Machine) enterReadOnlyMode(r *Realm, s3 bool) {
	outer := m.enclosingStretch(r)
	m.setViewOnly()
	m.viewRealm = r
	m.viewS3 = s3
	m.Alloc.currentRealmID = r.ID
	m.Alloc.currentRealmPath = r.Path
	if outer != 0 {
		m.Alloc.scratch = outer
	}
}

// enclosingStretch returns the scratch number of r's read-only stretch that
// encloses the running code with no writing call in between, or zero: r's
// re-entry through other code (a callback it passed down) continues it.
func (m *Machine) enclosingStretch(r *Realm) uint32 {
	cur := m.Alloc.scratch
	if cur == 0 {
		return 0
	}
	if m.viewRealm != nil && m.viewRealm.Path == r.Path {
		return cur
	}
	var found uint32
	for i := len(m.Frames) - 1; i >= 0; i-- {
		fr := &m.Frames[i]
		if !fr.IsCall() {
			continue
		}
		m.incrCPU(OpCPUSlopeEnterCrossing)
		if fr.LastScratch == 0 {
			break
		}
		if fr.LastViewRealm != nil && fr.LastViewRealm.Path == r.Path {
			found = fr.LastScratch
			break
		}
	}
	return found
}

func (m *Machine) setRealm(r *Realm) {
	m.Realm = r
	m.viewOnly = false
	m.viewRealm = nil
	m.viewS3 = false
	m.Alloc.scratch = 0
	m.Alloc.viewHoldID = PkgID{}
	if r != nil {
		m.Alloc.currentRealmID = r.ID
		m.Alloc.currentRealmPath = r.Path
	} else {
		m.Alloc.currentRealmID = PkgID{}
		m.Alloc.currentRealmPath = ""
	}
}

// assertBorrowedRealm panics (debug builds only) when a borrow rule is about
// to set m.Realm to nil for a package that MUST carry a realm — /r/, /e/, /p/, or
// stdlib. That would silently put the machine in "single-user mode"
// (IsReadonly/isExternalRealm short-circuit on nil m.Realm) and reopen the
// nil-realm cross-realm write hole. _test overlays and uverse legitimately
// have no realm and are excluded (none of the predicates match them).
func assertBorrowedRealm(pkgPath string, r *Realm) {
	if debugAssert && r == nil &&
		(IsRealmPath(pkgPath) || IsEphemeralPath(pkgPath) || isImmutableLibraryPath(pkgPath)) {
		panic("borrow rule set m.Realm=nil for realm-bearing package: " + pkgPath)
	}
}

//----------------------------------------
// top level Run* methods.

// Upon restart, preprocess all MemPackage and save blocknodes.
// This is a temporary measure until we optimize/make-lazy.
//
// NOTE: package paths not beginning with gno.land will be allowed to override,
// to support cases of stdlibs processed through [RunMemPackagesWithOverrides].
func (m *Machine) PreprocessAllFilesAndSaveBlockNodes() {
	// Every stored package was admitted when it was deployed, and a cap here
	// could only stop the node from starting: what preprocess charges stays
	// in memory whether or not the node restarts. So the walk charges an
	// uncapped allocator, and the store's own comes back unchanged, since
	// BeginTransaction copies its cap into every transaction's allocator.
	saved := m.Store.GetAllocator()
	m.Store.SetAllocator(NewAllocator(math.MaxInt64))
	defer m.Store.SetAllocator(saved)
	ch := m.Store.IterMemPackage()
	for mpkg := range ch {
		// IterMemPackage never yields nil: its producer already skips
		// prod-less packages before sending.
		mpkg = MPFProd.FilterMemPackage(mpkg)
		fset := m.ParseMemPackage(mpkg)
		pn := NewPackageNode(Name(mpkg.Name), mpkg.Path, fset)
		if MemPackageIsInterrealmV3(mpkg) {
			pn.SetAttribute(ATTR_INTERREALM_V3, true)
		}
		m.Store.SetBlockNode(pn)
		PredefineFileSet(m.Store, pn, fset)
		for _, fn := range fset.Files {
			// Save Types to m.Store (while preprocessing).
			fn = Preprocess(m.Store, pn, fn).(*FileNode)
			// Save BlockNodes to m.Store.
			SaveBlockNodes(m.Store, fn)
		}
		// Normally, the fileset would be added onto the
		// package node only after runFiles(), but we cannot
		// run files upon restart (only preprocess them).
		// So, add them here instead.
		// TODO: is this right?
		if pn.FileSet == nil {
			pn.FileSet = fset
		}
		// pn.FileSet != nil happens for non-realm file tests.
		// TODO ensure the files are the same.
	}
}

//----------------------------------------
// top level Run* methods.

// Sorts the package, then sets the package if doesn't exist, runs files, saves
// mpkg and corresponding package node, package value, and types to store. Save
// is set to false for tests where package values may be native.
// If save is true, mpkg must be of type.IsStorable().
// NOTE: Production systems must separately check mpkg.type if save, typically
// you will want to ensure that it is MPUserAll, not MPUserProd or MPUserTest.
// NOTE: Does not validate the mpkg. Caller must validate the mpkg before
// calling.
func (m *Machine) RunMemPackage(mpkg *std.MemPackage, save bool) (*PackageNode, *PackageValue) {
	return m.RunMemPackageOverRealm(mpkg, save, nil)
}

// RunMemPackageOverRealm works as [RunMemPackage], except that the package it
// builds takes over prior rather than starting a realm of its own.
//
// prior is the realm record persisted at mpkg.Path, and nil for a path that
// holds no realm yet. Handing it over is what keeps a redeployment's ObjectIDs
// clear of the objects the path already holds, and its storage deposit
// accounted against what those objects were charged. It must be that path's
// own record, and save must be true.
func (m *Machine) RunMemPackageOverRealm(mpkg *std.MemPackage, save bool, prior *Realm) (*PackageNode, *PackageValue) {
	if bm.Enabled {
		bm.InitMeasure()
		if bm.StorageEnabled {
			defer bm.FinishStore()
		}
	}
	return m.runMemPackage(mpkg, save, false, prior)
}

// RunMemPackageWithOverrides works as [RunMemPackage], however after parsing,
// declarations are filtered removing duplicate declarations.  To control which
// declaration overrides which, use [ReadMemPackageFromList], putting the
// overrides at the top of the list.
// If save is true, mpkg must be of type.IsStorable().
// NOTE: Production systems must separately check mpkg.type if save, typically
// you will want to ensure that it is MPUserAll, not MPUserProd or MPUserTest.
// NOTE: Does not validate the mpkg, except when saving validates a mpkg with
// its type.
func (m *Machine) RunMemPackageWithOverrides(mpkg *std.MemPackage, save bool) (*PackageNode, *PackageValue) {
	return m.runMemPackage(mpkg, save, true, nil)
}

func (m *Machine) runMemPackage(mpkg *std.MemPackage, save, overrides bool, prior *Realm) (*PackageNode, *PackageValue) {
	// validate mpkg.Type.
	mptype := mpkg.Type.(MemPackageType)
	if save && !mptype.IsStorable() {
		panic(fmt.Sprintf("mempackage type must be storable, but got %v", mptype))
	}
	// An unsaved run must not touch a persisted realm: a finalize reached
	// from init advances the live counter and saves objects for a package
	// this run never stores. A record from another path would mint the
	// package value off the wrong counter, then save itself over that
	// path's record.
	if prior != nil {
		if !save {
			panic(fmt.Sprintf(
				"prior realm %s requires save: an unsaved run must not touch a persisted realm",
				prior.Path))
		}
		if prior.Path != mpkg.Path {
			panic(fmt.Sprintf(
				"prior realm %s is not the realm of package %s",
				prior.Path, mpkg.Path))
		}
	}
	// If All, demote to Prod when parsing,
	// if Test or Integration, keep it as is,
	// but in any case save everything if save.
	mptype = mptype.AsRunnable()
	// sort mpkg.
	mpkg.Sort()
	// parse files.
	files := m.ParseMemPackageAsType(mpkg, mptype)
	mod, err := gnomod.ParseMemPackage(mpkg)
	private := false
	if err == nil && mod != nil {
		private = mod.Private
	}

	// make and set package if doesn't exist.
	pn := (*PackageNode)(nil)
	pv := (*PackageValue)(nil)
	if m.Package != nil && m.Package.PkgPath == mpkg.Path {
		pv = m.Package
		loc := PackageNodeLocation(mpkg.Path)
		pn = m.Store.GetBlockNode(loc).(*PackageNode)
	} else {
		pn = NewPackageNode(Name(mpkg.Name), mpkg.Path, &FileSet{})
		pv = pn.NewPackage(m.Alloc)
		pv.SetPrivate(private)
		if prior != nil {
			// NewPackage's blank realm counts ObjectIDs from zero, over the
			// objects the path already holds, and drops their storage deposit.
			pv.SetRealm(prior)
		}
		m.Store.SetBlockNode(pn)
		m.Store.SetCachePackage(pv)
	}
	if MemPackageIsInterrealmV3(mpkg) {
		pn.SetAttribute(ATTR_INTERREALM_V3, true)
	}
	m.SetActivePackage(pv)
	prevAddPkgID := m.addPkgID
	m.addPkgID = pv.PkgID
	defer func() { m.addPkgID = prevAddPkgID }()
	// run files.
	updates := m.runFileDecls(overrides, files.Files...)
	// populate pv.fBlocksMap.
	pv.deriveFBlocksMap(m.Store)
	// save package value and mempackage.
	// XXX save condition will be removed once gonative is removed.
	var throwaway *Realm
	if save {
		// store new package values and types
		throwaway = m.saveNewPackageValuesAndTypes()
		if throwaway != nil {
			m.setRealm(throwaway)
		}
	}
	// run init functions
	m.runInitFromUpdates(pv, updates)
	// save again after init.
	if save {
		m.resavePackageValues(throwaway)
		// store mempackage; we already validated type.
		m.Store.AddMemPackage(mpkg, mpkg.Type.(MemPackageType))
		if throwaway != nil {
			m.setRealm(nil)
		}
	}

	return pn, pv
}

type redeclarationErrors []Name

func (r redeclarationErrors) Error() string {
	var b strings.Builder
	b.WriteString("redeclarations for identifiers: ")
	for idx, s := range r {
		b.WriteString(strconv.Quote(string(s)))
		if idx != len(r)-1 {
			b.WriteString(", ")
		}
	}
	return b.String()
}

func (r redeclarationErrors) add(newI Name) redeclarationErrors {
	if slices.Contains(r, newI) {
		return r
	}
	return append(r, newI)
}

// checkDuplicates returns an error if there are duplicate declarations in the fset.
func checkDuplicates(fset *FileSet) error {
	defined := make(map[Name]struct{}, 128)
	var duplicated redeclarationErrors
	for _, f := range fset.Files {
		for _, d := range f.Decls {
			var name Name
			switch d := d.(type) {
			case *FuncDecl:
				if d.Name == "init" {
					continue
				}
				name = d.Name
				if d.IsMethod {
					name = Name(destar(d.Recv.Type).String()) + "." + name
				}
			case *TypeDecl:
				name = d.Name
			case *ValueDecl:
				for _, nx := range d.NameExprs {
					if nx.Name == blankIdentifier {
						continue
					}
					if _, ok := defined[nx.Name]; ok {
						duplicated = duplicated.add(nx.Name)
					}
					defined[nx.Name] = struct{}{}
				}
				continue
			default:
				continue
			}
			if name == blankIdentifier {
				continue
			}
			if _, ok := defined[name]; ok {
				duplicated = duplicated.add(name)
			}
			defined[name] = struct{}{}
		}
	}
	if len(duplicated) > 0 {
		return duplicated
	}
	return nil
}

func destar(x Expr) Expr {
	if x, ok := x.(*StarExpr); ok {
		return x.X
	}
	return x
}

// Stacktrace returns the stack trace of the machine.
// It collects the executions and frames from the machine's frames and statements.
func (m *Machine) Stacktrace() (stacktrace Stacktrace) {
	if len(m.Frames) == 0 {
		return
	}

	// Past maxStacktraceSize calls only the outermost and innermost halves are
	// kept. Each kept call is found by a binary search on numTraceCalls.
	const halfMax = maxStacktraceSize / 2
	total := m.numTraceCalls()
	listed := min(total, maxStacktraceSize)
	stacktrace.NumFramesElided = total - listed
	calls := make([]StacktraceCall, 0, listed)
	for k := range listed {
		n := listed - k
		if k < halfMax {
			n = total - k
		}
		i := sort.Search(len(m.Frames), func(j int) bool {
			return m.Frames[j].numTraceCalls >= n
		})
		fr := &m.Frames[i]
		calls = append(calls, StacktraceCall{
			CallExpr: fr.Source.(*CallExpr),
			IsDefer:  fr.IsDefer,
			FuncLoc:  fr.Func.GetSource(m.Store).GetLocation(),
			FuncName: stacktraceFuncName(fr),
		})
	}

	stacktrace.Calls = calls

	if m.LastFrame().Func != nil && m.LastFrame().Func.IsNative() {
		stacktrace.LastLine = -1 // special line for native.
	} else {
		if m.Lastline != 0 {
			stacktrace.LastLine = m.Lastline
			return
		}

		if len(m.Stmts) == 0 {
			// Finalize-time panics (e.g., persistence checks in saveObject)
			// run with an empty stmt stack — there's no current statement
			// to attribute a line to. Leave LastLine zero.
			return
		}
		ls := m.PeekStmt(1)
		if bs, ok := ls.(*bodyStmt); ok {
			if last := bs.LastStmt(); last != nil {
				stacktrace.LastLine = last.GetLine()
			}
			return
		}
	}
	return
}

// Convenience for tests.
// Production must not use this, because realm package init
// must happen after persistence and realm finalization,
// then changes from init persisted again.
// m.Package must match fns's package path.
// XXX delete?
func (m *Machine) RunFiles(fns ...*FileNode) {
	pv := m.Package
	if pv == nil {
		panic("RunFiles requires Machine.Package")
	}
	prevAddPkgID := m.addPkgID
	m.addPkgID = pv.PkgID
	defer func() { m.addPkgID = prevAddPkgID }()
	rlm := pv.GetRealm()
	if rlm == nil && pv.IsRealm() {
		rlm = NewRealm(pv.PkgPath) // throwaway
	}
	updates := m.runFileDecls(IsStdlib(pv.PkgPath), fns...)
	if rlm != nil {
		pb := pv.GetBlock(m.Store)
		for _, update := range updates {
			// XXX simplify.
			if hiv, ok := update.V.(*HeapItemValue); ok {
				rlm.DidUpdate(m, pb, nil, hiv)
			} else {
				rlm.DidUpdate(m, pb, nil, update.GetFirstObject(m.Store))
			}
		}
	}
	m.runInitFromUpdates(pv, updates)
	if rlm != nil {
		rlm.FinalizeRealmTransaction(m.Store, m.Alloc.s3Written)
	}
}

// PreprocessFiles runs Preprocess on the given files. It is used to detect
// compile-time errors in the package. It is also used to preprocess files from
// the package getter for tests, e.g. from "gnovm/tests/files/extern/*", or from
// "examples/*".
func (m *Machine) PreprocessFiles(pkgName, pkgPath string, fset *FileSet, save, withOverrides bool) (*PackageNode, *PackageValue) {
	if !withOverrides {
		if err := checkDuplicates(fset); err != nil {
			panic(fmt.Errorf("running package %q: %w", pkgName, err))
		}
	}
	pn := NewPackageNode(Name(pkgName), pkgPath, fset)
	for _, fn := range fset.Files {
		if fn.GetAttribute(ATTR_INTERREALM_V3) == true {
			pn.SetAttribute(ATTR_INTERREALM_V3, true)
			break
		}
	}
	pv := pn.NewPackage(m.Alloc)
	pb := pv.GetBlock(m.Store)
	m.SetActivePackage(pv)
	m.Store.SetBlockNode(pn)
	PredefineFileSet(m.Store, pn, fset)
	for _, fn := range fset.Files {
		fn = Preprocess(m.Store, pn, fn).(*FileNode)
		// After preprocessing, save blocknodes to store.
		SaveBlockNodes(m.Store, fn)
		// Make block for fn.
		// Each file for each *PackageValue gets its own file *Block,
		// with values copied over from each file's
		// *FileNode.StaticBlock.
		fb := m.Alloc.NewBlock(fn, pb)
		fb.Values = make([]TypedValue, len(fn.StaticBlock.Values))
		copy(fb.Values, fn.StaticBlock.Values)
		pv.AddFileBlock(fn.FileName, fb)
	}
	// Get new values across all files in package.
	pn.PrepareNewValues(m.Alloc, pv)
	// save package value.
	var throwaway *Realm
	if save {
		// store new package values and types
		throwaway = m.saveNewPackageValuesAndTypes()
		if throwaway != nil {
			m.setRealm(throwaway)
		}
		m.resavePackageValues(throwaway)
		if throwaway != nil {
			m.setRealm(nil)
		}
	}
	return pn, pv
}

// initHeap is a min-heap of pending-declaration indices, used by runFileDecls
// to always pick the earliest-in-declaration-order ready entry.
type initHeap []int

func (h initHeap) Len() int           { return len(h) }
func (h initHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h initHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *initHeap) Push(x any)        { *h = append(*h, x.(int)) }

func (h *initHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}

// Add files to the package's *FileSet and run decls in them.
// This will also run each init function encountered.
// Returns the updated typed values of package.
// m.Package must match fns's package path.
func (m *Machine) runFileDecls(withOverrides bool, fns ...*FileNode) []TypedValue {
	// Files' package names must match the machine's active one.
	// if there is one.
	for _, fn := range fns {
		if fn.PkgName != "" && fn.PkgName != m.Package.PkgName {
			panic(fmt.Sprintf("expected package name [%s] but got [%s]!",
				m.Package.PkgName, fn.PkgName))
		}
	}
	// Add files to *PackageNode.FileSet.
	pv := m.Package
	pb := pv.GetBlock(m.Store)
	pn := pb.GetSource(m.Store).(*PackageNode)
	for _, fn := range fns {
		if fn.GetAttribute(ATTR_INTERREALM_V3) == true {
			pn.SetAttribute(ATTR_INTERREALM_V3, true)
			break
		}
	}
	fs := &FileSet{Files: fns}
	fdeclared := map[Name]struct{}{}
	if pn.FileSet == nil {
		pn.FileSet = fs
	} else {
		// collect pre-existing declared names
		for _, fn := range pn.FileSet.Files {
			for _, decl := range fn.Decls {
				for _, name := range decl.GetDeclNames() {
					fdeclared[name] = struct{}{}
				}
			}
		}
		// add fns to pre-existing fileset.
		pn.FileSet.AddFiles(fns...)
	}
	if !withOverrides {
		if err := checkDuplicates(pn.FileSet); err != nil {
			panic(fmt.Errorf("running package %q: %w", pv.PkgPath, err))
		}
	}

	// Predefine declarations across all files.
	PredefineFileSet(m.Store, pn, fs)

	// Preprocess each new file.
	for _, fn := range fns {
		// Preprocess file.
		// NOTE: Most of the declaration is handled by
		// Preprocess and any constant values set on
		// pn.StaticBlock, and those values are copied to the
		// runtime package value via PrepareNewValues.  Then,
		// non-constant var declarations and file-level imports
		// are re-set in runDeclaration(,true).
		fn = Preprocess(m.Store, pn, fn).(*FileNode)
		if debug {
			debug.Printf("PREPROCESSED FILE: %v\n", fn)
		}
		// After preprocessing, save blocknodes to store.
		SaveBlockNodes(m.Store, fn)
		// Make block for fn.
		// Each file for each *PackageValue gets its own file *Block,
		// with values copied over from each file's
		// *FileNode.StaticBlock.
		fb := m.Alloc.NewBlock(fn, pb)
		fb.Values = make([]TypedValue, len(fn.StaticBlock.Values))
		copy(fb.Values, fn.StaticBlock.Values)
		pv.AddFileBlock(fn.FileName, fb)
	}

	// Get new values across all files in package.
	updates := pn.PrepareNewValues(m.Alloc, pv)

	// To initialize package variables, Go's spec says the following:
	//    Within a package, package-level variable initialization proceeds
	//    stepwise, with each step selecting the variable earliest in declaration
	//    order which has no dependencies on uninitialized variables.
	//
	// Implementation: Kahn's topological sort with declaration-order tiebreaking
	// via a min-heap keyed on declaration index.
	//
	// Phase 1: Collect all non-FuncDecl declarations in source order and compute
	// effective deps (collapsing FuncDecl edges) once for all declarations.
	// Phase 2: Build reverse-dep index and unsatisfied counts, then use a
	// min-heap to always pick the earliest-in-declaration-order ready entry.

	// Build ordered pending list from all non-FuncDecl decls, preserving source
	// declaration order. declFiles tracks which FileNode each decl belongs to.
	var pending []Decl
	var declFiles []*FileNode
	for _, fn := range fns {
		for _, decl := range fn.Decls {
			if _, ok := decl.(*FuncDecl); ok {
				continue
			}
			pending = append(pending, decl)
			declFiles = append(declFiles, fn)
		}
	}

	// Compute effective deps for all decls at once (memoized DFS, O(V+E)).
	effectiveDeps := resolveEffectiveDeps(pending, pn, fdeclared)

	// Build reverse deps and unsatisfied counts. reverseDeps maps a ValueDecl
	// to the indices of pending entries that depend on it.
	unsatisfied := make([]int, len(pending))
	reverseDeps := map[*ValueDecl][]int{}
	for i, decl := range pending {
		deps := effectiveDeps[decl]
		unsatisfied[i] = len(deps)
		for _, dep := range deps {
			reverseDeps[dep] = append(reverseDeps[dep], i)
		}
	}

	// Seed heap with zero-dep entries.
	ready := &initHeap{}
	for i := range pending {
		if unsatisfied[i] == 0 {
			heap.Push(ready, i)
		}
	}

	// Kahn's loop: always pop the earliest-in-declaration-order ready entry.
	for ready.Len() > 0 {
		idx := heap.Pop(ready).(int)
		decl := pending[idx]
		fb := pv.GetFileBlock(m.Store, declFiles[idx].FileName)
		m.PushBlock(fb)
		m.runDeclaration(decl)
		m.PopBlock()
		for _, n := range decl.GetDeclNames() {
			fdeclared[n] = struct{}{}
		}
		// Notify dependents; enqueue newly-ready ones.
		if vd, ok := decl.(*ValueDecl); ok {
			for _, depIdx := range reverseDeps[vd] {
				unsatisfied[depIdx]--
				if unsatisfied[depIdx] == 0 {
					heap.Push(ready, depIdx)
				}
			}
		}
	}

	// Sanity check: all entries must have been processed. If any remain,
	// it means resolveEffectiveDeps missed a cycle or the reverse-dep
	// notification has a gap.
	for i, decl := range pending {
		if unsatisfied[i] > 0 {
			panic(fmt.Sprintf(
				"incomplete initialization: %v still has %d unsatisfied deps",
				decl.GetDeclNames(), unsatisfied[i],
			))
		}
	}

	return updates
}

// Run new init functions.
// Go spec: "To ensure reproducible initialization
// behavior, build systems are encouraged to present
// multiple files belonging to the same package in
// lexical file name order to a compiler."
// If m.Realm is set `init(cur realm)` works too.
func (m *Machine) runInitFromUpdates(pv *PackageValue, updates []TypedValue) {
	// Only for the init functions make the origin caller
	// the package addr.
	for _, tv := range updates {
		if tv.IsDefined() && tv.T.Kind() == FuncKind && tv.V != nil {
			fv, ok := tv.V.(*FuncValue)
			if !ok {
				continue // skip native functions.
			}
			if strings.HasPrefix(string(fv.Name), "init.") {
				fb := pv.GetFileBlock(m.Store, fv.FileName)
				m.PushBlock(fb)
				maybeCrossing := m.Realm != nil
				m.runFunc(StageAdd, fv.Name, maybeCrossing)
				m.PopBlock()
			}
		}
	}
}

// Save the machine's package using realm finalization deep crawl.
// Also saves declared types.
// This happens before any init calls.
// Returns a throwaway realm package is not a realm,
// such as stdlibs or /p/ packages.
func (m *Machine) saveNewPackageValuesAndTypes() (throwaway *Realm) {
	// save package value and dependencies.
	pv := m.Package
	if pv.IsRealm() {
		rlm := pv.Realm
		rlm.MarkNewReal(pv)
		rlm.FinalizeRealmTransaction(m.Store, m.Alloc.s3Written)
		// save package realm info.
		m.Store.SetPackageRealm(rlm)
	} else { // use a throwaway realm.
		rlm := NewRealm(pv.PkgPath)
		rlm.MarkNewReal(pv)
		rlm.FinalizeRealmTransaction(m.Store, m.Alloc.s3Written)
		throwaway = rlm
	}
	// save declared types — only those that belong to this package.
	// Aliases to uverse types or to types from other packages have a
	// DeclaredType.PkgPath pointing elsewhere; persisting them here would
	// be redundant (cross-pkg: the owning pkg already SetType'd them;
	// uverse: lives in the in-memory VM registry, not in chain state).
	if bv, ok := pv.Block.(*Block); ok {
		for _, tv := range bv.Values {
			if tvv, ok := tv.V.(TypeValue); ok {
				if dt, ok := tvv.Type.(*DeclaredType); ok && dt.PkgPath == pv.PkgPath {
					m.Store.SetType(dt)
				}
			}
		}
	}
	return
}

// Resave any changes to realm after init calls.
// Pass in the realm from m.saveNewPackageValuesAndTypes()
// in case a throwaway was created.
func (m *Machine) resavePackageValues(rlm *Realm) {
	// save package value and dependencies.
	pv := m.Package
	if pv.IsRealm() {
		rlm = pv.Realm
		rlm.FinalizeRealmTransaction(m.Store, m.Alloc.s3Written)
		// re-save package realm info.
		m.Store.SetPackageRealm(rlm)
	} else { // use the throwaway realm.
		rlm.FinalizeRealmTransaction(m.Store, m.Alloc.s3Written)
	}
	// types were already saved, and should not change
	// even after running the init function.
}

func (m *Machine) runFunc(st Stage, fn Name, maybeCrossing bool) {
	if maybeCrossing {
		pv := m.Package
		pb := pv.GetBlock(m.Store)
		pn := pb.GetSource(m.Store).(*PackageNode)
		ft := pn.GetStaticTypeOf(m.Store, fn).(*FuncType)
		if ft.IsCrossing() {
			// .cur is a special keyword for non-crossing calls of
			// a crossing function where `cur` is not available
			// from m.RunFuncMaybeCrossing().
			//
			// `main(cur realm)` and `init(cur realm)` are
			// considered to have already crossed at "frame -1", so
			// we do not want to cross-call main, and the behavior
			// is identical to main(), like wise init().
			m.RunStatement(st, S(Call(Nx(fn), Nx(".cur"))))
			return
		}
	}
	m.RunStatement(st, S(Call(Nx(fn))))
}

func (m *Machine) RunMain() {
	m.runFunc(StageRun, "main", false)
}

// This is used for realm filetests which may declare
// either main() or main(cur crossing).
func (m *Machine) RunMainMaybeCrossing() {
	m.runFunc(StageRun, "main", true)
}

// MaybeInjectCurForEval prepends `.cur` as the first argument to xx when
// xx is a CallExpr whose target is a crossing function declared in the
// current package. This mirrors the init/main optional-cur pattern
// (runFunc(maybeCrossing=true) above): callers of QueryEval get
// crossing-aware dispatch for free, so realms can opt into
// `Render(cur realm, path string) string` (or any crossing getter)
// without breaking the qeval contract.
//
// The injected `.cur` is the preprocessor-special name that resolves
// (preprocess.go) to NewConcreteRealm(nil, ctxpn.PkgPath, gOriginRealmTV)
// — i.e., the realm's own authority with origin as previous, treated as
// "frame -1 already crossed" exactly like init/main.
//
// No-op when:
//   - xx isn't a CallExpr
//   - the callee isn't a simple NameExpr in this package (selectors,
//     chained calls, closures, method expressions all fall through)
//   - the resolved function isn't a crossing function
//   - the name is unknown (typo'd — let normal eval surface the error)
//
// The user MUST omit the cur argument in the query expression. The chain
// owns the cur for the query path; a user-supplied first arg would land
// in arg position 2 and fail with an arity/type error at preprocess.
func (m *Machine) MaybeInjectCurForEval(xx Expr) {
	ce, ok := xx.(*CallExpr)
	if !ok {
		return
	}
	nx, ok := ce.Func.(*NameExpr)
	if !ok {
		return
	}
	pv := m.Package
	pb := pv.GetBlock(m.Store)
	pn := pb.GetSource(m.Store).(*PackageNode)
	if _, ok := pn.GetLocalIndex(nx.Name); !ok {
		return
	}
	ft, ok := pn.GetStaticTypeOf(m.Store, nx.Name).(*FuncType)
	if !ok || !ft.IsCrossing() {
		return
	}
	ce.Args = append([]Expr{Nx(".cur")}, ce.Args...)
}

// Evaluate throwaway expression in new block scope.
// If x is a function call, it may return any number of
// results including 0.  Otherwise it returns 1.
// Input must not have been preprocessed, that is,
// it should not be the child of any parent.
func (m *Machine) Eval(x Expr) []TypedValue {
	if debug {
		m.Printf("Machine.Eval(%v)\n", x)
	}
	if bm.Enabled {
		// reset the benchmark
		bm.InitMeasure()
		if bm.StorageEnabled {
			defer bm.FinishStore()
		}
	}
	// X must not have been preprocessed.
	if x.GetAttribute(ATTR_PREPROCESSED) != nil {
		panic(fmt.Sprintf(
			"Machine.Eval(x) expression already preprocessed: %s",
			x.String(),
		))
	}
	// Preprocess input using last block context.
	last := m.LastBlock().GetSource(m.Store)
	// Transform expression to ensure isolation.
	// This is to ensure that the parent context
	// doesn't get modified.
	// XXX Just use a BlockStmt?
	if _, ok := x.(*CallExpr); !ok {
		x = Call(Fn(nil, Flds("x", InterfaceT(nil)),
			Ss(
				Return(x),
			)))
	}
	// else,x already creates its own scope.
	// Preprocess x.
	x = Preprocess(m.Store, last, x).(Expr)
	// Evaluate x.
	start := len(m.Values)
	m.PushOp(OpHalt)
	m.PushExpr(x)
	m.PushOp(OpEval)
	m.Run(StageRun)
	res := m.ReapValues(start)
	return res
}

// Evaluate any preprocessed expression statically.
// This is primiarily used by the preprocessor to evaluate
// static types and values.
func (m *Machine) EvalStatic(last BlockNode, x Expr) TypedValue {
	if debug {
		m.Printf("Machine.EvalStatic(%v, %v)\n", last, x)
	}
	// X must have been preprocessed.
	if x.GetAttribute(ATTR_PREPROCESSED) == nil {
		panic(fmt.Sprintf(
			"Machine.EvalStatic(x) expression not yet preprocessed: %s",
			x.String(),
		))
	}
	// Temporarily push last to m.Blocks.
	m.PushBlock(last.GetStaticBlock().GetBlock())
	// Evaluate x.
	start := len(m.Values)
	m.PushOp(OpHalt)
	m.PushOp(OpPopBlock)
	m.PushExpr(x)
	m.PushOp(OpEval)
	m.Run(StagePre)
	res := m.ReapValues(start)
	if len(res) != 1 {
		panic("should not happen")
	}
	return res[0]
}

// Evaluate the type of any preprocessed expression statically.
// This is primiarily used by the preprocessor to evaluate
// static types of nodes.
func (m *Machine) EvalStaticTypeOf(last BlockNode, x Expr) Type {
	if debug {
		m.Printf("Machine.EvalStaticTypeOf(%v, %v)\n", last, x)
	}
	// X must have been preprocessed or a predefined func lit expr.
	if x.GetAttribute(ATTR_PREPROCESSED) == nil &&
		x.GetAttribute(ATTR_PREPROCESS_SKIPPED) == nil &&
		x.GetAttribute(ATTR_PREPROCESS_INCOMPLETE) == nil {
		panic(fmt.Sprintf(
			"Machine.EvalStaticTypeOf(x) expression not yet preprocessed: %s",
			x.String(),
		))
	}
	// Temporarily push last to m.Blocks.
	m.PushBlock(last.GetStaticBlock().GetBlock())
	// Evaluate x.
	start := len(m.Values)
	m.PushOp(OpHalt)
	m.PushOp(OpPopBlock)
	m.PushExpr(x)
	m.PushOp(OpStaticTypeOf)
	m.Run(StagePre)
	res := m.ReapValues(start)
	if len(res) != 1 {
		panic("should not happen")
	}
	tv := res[0].V.(TypeValue)
	return tv.Type
}

// Runs a statement on a block. The block must not be a package node's block,
// but it may be a file block or anything else.  New names may be declared by
// the statement, so the block is expanded with its own source.
func (m *Machine) RunStatement(st Stage, s Stmt) {
	lb := m.LastBlock()
	last := lb.GetSource(m.Store)
	switch last.(type) {
	case *FileNode, *PackageNode:
		// NOTE: type decls and value decls are also statements, and
		// they add a name to m.LastBlock, except if last block is a
		// file/package block it adds to the parent package block.
		if d, ok := s.(Decl); ok {
			m.RunDeclaration(d)
			return // already pn.PrepareNewValues()'d.
		}
	}
	// preprocess s and expand last if needed.
	func() {
		oldNames := last.GetNumNames()
		defer func() {
			// if preprocess panics during `a := ...`,
			// the static block will have a new slot but not
			// the runtime block, causing issues later.
			newNames := last.GetNumNames()
			if oldNames != newNames {
				lb.ExpandWith(m.Alloc, last)
			}
		}()
		s = Preprocess(m.Store, last, s).(Stmt)
	}()
	// run s.
	m.PushOp(OpHalt)
	m.PushStmt(s)
	m.PushOp(OpExec)
	m.Run(st)
}

// Runs a declaration after preprocessing d.  If d was already preprocessed,
// call runDeclaration() instead.  No blocknodes are saved to store, and
// declarations are not realm compatible.
func (m *Machine) RunDeclaration(d Decl) {
	if fd, ok := d.(*FuncDecl); ok && fd.Name == "init" {
		// XXX or, consider running it, but why would this be needed?
		// from a repl there is no need for init() functions.
		// Also, there are complications with realms, where
		// the realm must be persisted before init(), and persisted again.
		panic("Machine.RunDeclaration cannot be used for init functions")
	}
	// Preprocess input using package block.  There should only
	// be one block right now, and it's a *PackageNode.
	pn := m.LastBlock().GetSource(m.Store).(*PackageNode)
	d = Preprocess(m.Store, pn, d).(Decl)
	// do not SaveBlockNodes(m.Store, d).
	pn.PrepareNewValues(m.Alloc, m.Package)
	prevAddPkgID := m.addPkgID
	if m.Package != nil {
		m.addPkgID = m.Package.PkgID
	}
	defer func() { m.addPkgID = prevAddPkgID }()
	m.runDeclaration(d)
	if debug {
		if pn != m.Package.GetBlock(m.Store).GetSource(m.Store) {
			panic("package mismatch")
		}
	}
}

// Declarations to be run within a body (not at the file or
// package level, for which evaluations happen during
// preprocessing).
func (m *Machine) runDeclaration(d Decl) {
	switch d := d.(type) {
	case *FuncDecl:
		// nothing to do.
		// closure and package already set
		// during PackageNode.NewPackage().
	case *ValueDecl:
		m.PushOp(OpHalt)
		m.PushStmt(d)
		m.PushOp(OpExec)
		m.Run(StageAdd)
	case *TypeDecl:
		m.PushOp(OpHalt)
		m.PushStmt(d)
		m.PushOp(OpExec)
		m.Run(StageAdd)
	default:
		// Do nothing for package constants.
	}
}

//----------------------------------------
// Op

type Op uint8

const (

	/* Control operators */
	OpInvalid             Op = 0x00 // invalid
	OpHalt                Op = 0x01 // halt (e.g. last statement)
	OpNoop                Op = 0x02 // no-op
	OpExec                Op = 0x03 // exec next statement
	OpPrecall             Op = 0x04 // sets X (func) to frame
	OpEnterCrossing       Op = 0x05 // before OpCall of a crossing function
	OpCall                Op = 0x06 // call(Frame.Func, [...])
	OpCallNativeBody      Op = 0x07 // call body is native
	OpDefer               Op = 0x0A // defer call(X, [...])
	OpCallDeferNativeBody Op = 0x0B // call body is native
	OpGo                  Op = 0x0C // go call(X, [...])
	OpSelect              Op = 0x0D // exec next select case
	OpSwitchClause        Op = 0x0E // exec next switch clause
	OpSwitchClauseCase    Op = 0x0F // exec next switch clause case
	OpTypeSwitch          Op = 0x10 // exec type switch clauses (all)
	OpIfCond              Op = 0x11 // eval cond
	OpPopValue            Op = 0x12 // pop X
	OpPopResults          Op = 0x13 // pop n call results
	OpPopBlock            Op = 0x14 // pop block NOTE breaks certain invariants.
	OpPopFrameAndReset    Op = 0x15 // pop frame and reset.
	OpPanic1              Op = 0x16 // pop exception and pop call frames. XXX DEPRECATED
	OpPanic2              Op = 0x17 // pop call frames.
	OpReturn              Op = 0x1A // return ...
	OpReturnAfterCopy     Op = 0x1B // return ... (with named results)
	OpReturnFromBlock     Op = 0x1C // return results (after defers)
	OpReturnToBlock       Op = 0x1D // copy results to block (before defer) XXX rename to OpCopyResultsToBlock
	OpReturnConvert       Op = 0x1E // convert the results of return f() in place

	/* Unary & binary operators */
	OpUpos  Op = 0x20 // + (unary)
	OpUneg  Op = 0x21 // - (unary)
	OpUnot  Op = 0x22 // ! (unary)
	OpUxor  Op = 0x23 // ^ (unary)
	OpUrecv Op = 0x25 // <- (unary) // TODO make expr
	OpLor   Op = 0x26 // ||
	OpLand  Op = 0x27 // &&
	OpEql   Op = 0x28 // ==
	OpNeq   Op = 0x29 // !=
	OpLss   Op = 0x2A // <
	OpLeq   Op = 0x2B // <=
	OpGtr   Op = 0x2C // >
	OpGeq   Op = 0x2D // >=
	OpAdd   Op = 0x2E // +
	OpSub   Op = 0x2F // -
	OpBor   Op = 0x30 // |
	OpXor   Op = 0x31 // ^
	OpMul   Op = 0x32 // *
	OpQuo   Op = 0x33 // /
	OpRem   Op = 0x34 // %
	OpShl   Op = 0x35 // <<
	OpShr   Op = 0x36 // >>
	OpBand  Op = 0x37 // &
	OpBandn Op = 0x38 // &^

	/* Other expression operators */
	OpEval         Op = 0x40 // eval next expression
	OpBinary1      Op = 0x41 // X op ?
	OpIndex1       Op = 0x42 // X[Y]
	OpIndex2       Op = 0x43 // (_, ok :=) X[Y]
	OpSelector     Op = 0x44 // X.Y
	OpSlice        Op = 0x45 // X[Low:High:Max]
	OpStar         Op = 0x46 // *X (deref or pointer-to)
	OpRef          Op = 0x47 // &X
	OpTypeAssert1  Op = 0x48 // X.(Type)
	OpTypeAssert2  Op = 0x49 // (_, ok :=) X.(Type)
	OpStaticTypeOf Op = 0x4A // static type of X
	OpCompositeLit Op = 0x4B // X{???}
	OpArrayLit     Op = 0x4C // [Len]{...}
	OpSliceLit     Op = 0x4D // []{value,...}
	OpSliceLit2    Op = 0x4E // []{key:value,...}
	OpMapLit       Op = 0x4F // X{...}
	OpStructLit    Op = 0x50 // X{...}
	OpFuncLit      Op = 0x51 // func(T){Body}
	OpConvert      Op = 0x52 // Y(X)
	OpFuncHandle   Op = 0x53 // declared func as a value

	/* Type operators */
	OpFieldType     Op = 0x70 // Name: X `tag`
	OpArrayType     Op = 0x71 // [X]Y{}
	OpSliceType     Op = 0x72 // []X{}
	OpPointerType   Op = 0x73 // mut *X, mut Named (plain *X is OpStar)
	OpInterfaceType Op = 0x74 // interface{...}
	OpChanType      Op = 0x75 // [<-]chan[<-]X
	OpFuncType      Op = 0x76 // func(params...)results...
	OpMapType       Op = 0x77 // map[X]Y
	OpStructType    Op = 0x78 // struct{...}

	/* Statement operators */
	OpAssign      Op = 0x80 // Lhs = Rhs
	OpAddAssign   Op = 0x81 // Lhs += Rhs
	OpSubAssign   Op = 0x82 // Lhs -= Rhs
	OpMulAssign   Op = 0x83 // Lhs *= Rhs
	OpQuoAssign   Op = 0x84 // Lhs /= Rhs
	OpRemAssign   Op = 0x85 // Lhs %= Rhs
	OpBandAssign  Op = 0x86 // Lhs &= Rhs
	OpBandnAssign Op = 0x87 // Lhs &^= Rhs
	OpBorAssign   Op = 0x88 // Lhs |= Rhs
	OpXorAssign   Op = 0x89 // Lhs ^= Rhs
	OpShlAssign   Op = 0x8A // Lhs <<= Rhs
	OpShrAssign   Op = 0x8B // Lhs >>= Rhs
	OpDefine      Op = 0x8C // X... := Y...
	OpInc         Op = 0x8D // X++
	OpDec         Op = 0x8E // X--

	/* Decl operators */
	OpValueDecl Op = 0x90 // var/const ...
	OpTypeDecl  Op = 0x91 // type ...

	/* Loop (sticky) operators (>= 0xD0) */
	OpSticky            Op = 0xD0 // not a real op.
	OpBody              Op = 0xD1 // if/block/switch/select.
	OpForLoop           Op = 0xD2
	OpRangeIter         Op = 0xD3
	OpRangeIterString   Op = 0xD4
	OpRangeIterMap      Op = 0xD5
	OpRangeIterArrayPtr Op = 0xD6
	OpReturnCallDefers  Op = 0xD7 // XXX rename to OpCallDefers
	OpVoid              Op = 0xFF // For profiling simple operation
)

const GasFactorCPU int64 = 1

//----------------------------------------
// "CPU" steps.

// incrCPUBigInt charges per-kilobit CPU gas for BigInt binary ops.
// slopePerKb is the gas cost per 1024 bits of max(lv, rv) bit length.
func (m *Machine) incrCPUBigInt(lv, rv *TypedValue, slopePerKb int64) {
	if lv.T == UntypedBigintType {
		lb := int64(lv.GetBigInt().BitLen())
		rb := int64(rv.GetBigInt().BitLen())
		m.incrCPU(max(lb, rb) * slopePerKb / 1024)
	}
}

// incrCPUBigIntQuad charges quadratic CPU gas for BigInt Mul.
// gas = (bits/32)^2 * slope / 32. Uses overflow.Mulp so a future
// maxAllocTx bump (current 500MB caps bit-length at ~4B, safe under
// int64) can't silently wrap into a negative charge.
func (m *Machine) incrCPUBigIntQuad(lv, rv *TypedValue, slope int64) {
	if lv.T == UntypedBigintType {
		lb := int64(lv.GetBigInt().BitLen()) / 32
		rb := int64(rv.GetBigInt().BitLen()) / 32
		m.incrCPU(overflow.Mulp(overflow.Mulp(lb, rb), slope) / 32)
	}
}

// ratDigits estimates the decimal digit count of a *big.Rat from its bit-length.
// 1 decimal digit ≈ 3.32 bits; we use /3 conservatively.
func ratDigits(r *big.Rat) int64 {
	if r == nil {
		return 1
	}
	bits := r.Num().BitLen() + r.Denom().BitLen()
	d := max(int64(bits)/3, 1)
	return d
}

// bigdecDigits estimates the decimal digit count of a BigdecValue, working
// for both the rat and float representations.
func bigdecDigits(bdv BigdecValue) int64 {
	if bdv.F != nil {
		// big.Float has a bounded mantissa (BigdecFloatPrec bits) plus an
		// exponent; the exponent contributes at most log10(2) per bit.
		bits := int64(bdv.F.Prec()) + int64(bdv.F.MantExp(nil))
		if bits < 0 {
			bits = -bits
		}
		return max(bits/3, 1)
	}
	return ratDigits(bdv.V)
}

// incrCPUBigDec charges per-100-digit CPU gas for BigDec binary ops.
func (m *Machine) incrCPUBigDec(lv, rv *TypedValue, slopePer100 int64) {
	if lv.T == UntypedBigdecType {
		lb := bigdecDigits(lv.GetBigDec())
		rb := bigdecDigits(rv.GetBigDec())
		m.incrCPU(max(lb, rb) * slopePer100 / 100)
	}
}

// incrCPUBigDecQuad charges quadratic CPU gas for BigDec Mul/Quo.
// gas = (digits/10)^2 * slope / 10. overflow.Mulp keeps the compute
// safe if maxAllocTx is ever raised.
func (m *Machine) incrCPUBigDecQuad(lv, rv *TypedValue, slope int64) {
	if lv.T == UntypedBigdecType {
		lb := bigdecDigits(lv.GetBigDec()) / 10
		rb := bigdecDigits(rv.GetBigDec()) / 10
		m.incrCPU(overflow.Mulp(overflow.Mulp(lb, rb), slope) / 10)
	}
}

// incrCPUBigUnary charges per-kilobit CPU gas for unary BigInt ops.
func (m *Machine) incrCPUBigUnary(xv *TypedValue, slopePerKb int64) {
	if xv.T == UntypedBigintType {
		bits := int64(xv.GetBigInt().BitLen())
		m.incrCPU(bits * slopePerKb / 1024)
	}
}

// incrCPUBigDecUnary charges per-100-digit CPU gas for unary BigDec ops.
func (m *Machine) incrCPUBigDecUnary(xv *TypedValue, slopePer100 int64) {
	if xv.T == UntypedBigdecType {
		digits := bigdecDigits(xv.GetBigDec())
		m.incrCPU(digits * slopePer100 / 100)
	}
}

func (m *Machine) incrCPU(cycles int64) {
	chargeCPUGas(m.GasMeter, cycles) // May panic if out of gas.
	m.Cycles += cycles
}

// chargeCPUGas charges cycles of CPU gas against gm (1 cycle = 1 gas via
// GasFactorCPU); nil gm is a no-op. It meters work done where no Machine is
// at hand — the interface-satisfaction BFS (checkImplementedBy), the
// closure-stack scan (findFirstClosure) and the captures it adds
// (addHeapCapture), the element copies of
// ArrayValue.Copy and StructValue.Copy, and the zero-fills of
// fillDefaultList and fillDefaultStructFields — during both preprocess (gm
// from preprocessGasMeterOf) and runtime (gm = m.GasMeter, which the
// allocator's meter mirrors). Unlike Machine.incrCPU it does not add to
// m.Cycles, so cycle telemetry leaves this work out. May panic with
// OutOfGasError.
func chargeCPUGas(gm store.GasMeter, cycles int64) {
	if gm != nil {
		gm.ConsumeGas(overflow.Mulp(cycles, GasFactorCPU), "CPUCycles")
	}
}

// preprocessGasMeterOf returns the per-transaction gas meter installed on
// st's preprocess allocator by the keeper, or nil when none is (tests,
// tooling). It is fetched per use and threaded down explicitly: a
// process-global would race and cross-bill gas between a query's
// preprocess and a concurrent DeliverTx.
func preprocessGasMeterOf(st Store) store.GasMeter {
	if st == nil {
		return nil
	}
	pa := st.GetPreprocessAllocator()
	if pa == nil {
		return nil
	}
	return pa.GetGasMeter()
}

const (
	// CPU gas costs: 1 gas = 1 nanosecond of wall time on reference hardware.
	// Reference: Intel Xeon Platinum 8168 @ 2.70GHz (DigitalOcean Dedicated).
	// Values are ns/op(pure) from bench_ops_test.go, minus alloc gas.
	// Parameterized ops use base cost here; per-N cost is added in the handler.
	// See gnovm/cmd/calibrate/op_bench_analysis.txt for full derivation.

	/* Control operators */
	OpCPUInvalid            = 1
	OpCPUHalt               = 1
	OpCPUNoop               = 1
	OpCPUExec               = 130
	OpCPUPrecallTypeConv    = 72  // type conversion
	OpCPUPrecallFunc        = 178 // function call
	OpCPUPrecallBoundMethod = 199 // bound method call
	// OpCPULazyBoundResolve is the extra CPU on top of OpCPUPrecallBoundMethod
	// charged per hop of the resolveLazyBound walk (once per stripped interface
	// layer), so deep/nested embedded-interface dispatch is metered by depth like
	// the eager concrete path. Single-hop resolution (the common case) charges it
	// once — gas-neutral with the prior per-call charge.
	// 529 is ratio-scaled: the lazy-vs-concrete bench delta on a dev machine,
	// anchored to OpCPUPrecallBoundMethod's known reference value, so the
	// machine-speed factor cancels; reused as the per-hop cost.
	// TODO(calibration): measure directly on the gas-table reference HW when
	// its numbers are next refreshed.
	OpCPULazyBoundResolve    = 529
	OpCPUEnterCrossing       = 520   // XXX arbitrary, not yet benchmarked
	OpCPUCall                = 40    // 0 params/0 captures, sans block creation (now in acquireBlock); ~36-44 measured
	OpCPUAcquireBlock        = 100   // block setup/recover in acquireBlock; ~91-102 measured (anchor Add_Int=81)
	OpCPUCallNativeBody      = 2205  // XXX arbitrary, not properly benchmarked
	OpCPUSubRealmBase        = 552   // realm.Sub: mirrors chain.packageAddress calibration (base)
	OpCPUSubRealmSlope       = 15201 // realm.Sub: per 1024 bytes of synthesized pkgpath (slope)
	OpCPUDefer               = 71
	OpCPUCallDeferNativeBody = 172 // XXX arbitrary, not properly benchmarked
	OpCPUGo                  = 1   // XXX not yet implemented
	OpCPUSelect              = 1   // XXX not yet implemented
	OpCPUSwitchClause        = 87
	OpCPUSwitchClauseCase    = 109 // max(match=109, miss=106)
	OpCPUTypeSwitch          = 280 // parameterized; base from fit (280.5); per-clause added in handler
	OpCPUIfCond              = 87  // max(true=86, false=87)
	OpCPUPopValue            = 1
	OpCPUPopResults          = 1
	OpCPUPopBlock            = 16
	OpCPUPopFrameAndReset    = 78
	OpCPUPanic1              = 629
	OpCPUPanic2              = 67
	OpCPUReturn              = 137
	OpCPUReturnAfterCopy     = 168
	OpCPUReturnFromBlock     = 167
	OpCPUReturnToBlock       = 119

	/* Unary & binary operators */
	OpCPUUpos      = 64
	OpCPUUneg      = 69
	OpCPUUnot      = 70
	OpCPUUxor      = 69
	OpCPUUrecv     = 1 // XXX not yet implemented
	OpCPULor       = 83
	OpCPULand      = 86 // benchmark: true=69, false=66; 86 includes dispatch overhead not isolated by benchops
	OpCPUEql       = 93 // max(int=85, float64=93); parameterized cases added in handler
	OpCPUNeq       = 83
	OpCPULss       = 73
	OpCPULeq       = 72
	OpCPUGtr       = 72
	OpCPUGeq       = 72
	OpCPUAddInt    = 81  // int add (81.0 ns)
	OpCPUAddFloat  = 148 // float64 add (148.0 ns)
	OpCPUAddString = 186 // string concat (191.5 ns - 5 alloc)
	OpCPUSubInt    = 70  // int sub (69.9 ns)
	OpCPUSubFloat  = 137 // float64 sub (137.3 ns)
	OpCPUBor       = 71
	OpCPUXor       = 71
	OpCPUMulInt    = 71  // int mul (70.8 ns)
	OpCPUMulFloat  = 142 // float64 mul (142.1 ns)
	OpCPUQuoInt    = 138 // int quo (137.7 ns)
	OpCPUQuoFloat  = 234 // float64 quo (234.1 ns)
	OpCPURem       = 142
	OpCPUShl       = 80
	OpCPUShr       = 79
	OpCPUBand      = 71
	OpCPUBandn     = 71

	/* Other expression operators */
	OpCPUEval                = 82  // parameterized for NameExpr; base from fit (81.7)
	OpCPUBinary1             = 69  // max(LAND true=69, LAND false=66)
	OpCPUIndex1              = 106 // max(array=102, slice=106, map/string similar)
	OpCPUIndex2              = 1014
	OpCPUSelectorField       = 101 // flat; field access (1-1000 fields all ~100ns)
	OpCPUSelectorVPValMethod = 635 // flat; all method paths: Val/DerefVal/Ptr/DerefPtr (684ns - 52 alloc)
	OpCPUSelectorInterface   = 276 // base; VPInterface, per-method added in handler. Was 751 (eager dispatch walked the trail here); the walk moved to call time (OpCPULazyBoundResolve), so the bind only does the method lookup + lazy-bind alloc now. TODO(calibration): ratio-scaled re-fit (~140ns pure); measure with OpCPULazyBoundResolve when the reference-HW numbers are next refreshed.
	OpCPUSlice               = 264 // max(array=258, slice=211, byte=264, 3idx=236, string=219)
	OpCPUStar                = 102
	OpCPURef                 = 210
	OpCPUTypeAssert1         = 83 // concrete; interface case parameterized in handler
	OpCPUTypeAssert2         = 96 // max(hit=85, miss=96)
	// TODO: OpCPUStaticTypeOf is an arbitrary number.
	// A good way to benchmark this is yet to be determined.
	OpCPUStaticTypeOf    = 520 // XXX arbitrary
	OpCPUCompositeLit    = 76
	OpCPUArrayLit        = 292 // base from fit; per-element added in handler
	OpCPUSliceLit        = 342 // base from fit; per-element added in handler
	OpCPUSliceLit2       = 966 // base from fit; per-alloc-size added in handler
	OpCPUMapLit          = 536 // base; per-entry added in handler (fit base negative, clamped to ~536)
	OpCPUStructLit       = 326 // base from fit; per-field added in handler (max of unnamed=307, named=326)
	OpCPUFuncLit         = 269 // base from fit; per-capture added in handler
	OpCPUConvertNumeric  = 151 // int->int64 and similar (151.2 ns)
	OpCPUConvertStrBytes = 363 // string->[]byte (381.7 ns - 19 alloc)

	/* Type operators */
	OpCPUFieldType     = 164 // (164.4 ns)
	OpCPUArrayType     = 153
	OpCPUSliceType     = 152
	OpCPUPointerType   = 102 // mut forms only; priced as OpStar
	OpCPUInterfaceType = 382 // base from fit; per-method added in handler
	OpCPUChanType      = 153
	OpCPUFuncType      = 283 // base from fit (283.2); per-param+result added in handler
	OpCPUMapType       = 150
	OpCPUStructType    = 321 // base from fit; per-field added in handler

	/* Statement operators */
	OpCPUAssign      = 89 // base from fit; per-LHS added in handler
	OpCPUAddAssign   = 97
	OpCPUSubAssign   = 88
	OpCPUMulAssign   = 86
	OpCPUQuoAssign   = 166
	OpCPURemAssign   = 169
	OpCPUBandAssign  = 89
	OpCPUBandnAssign = 88
	OpCPUBorAssign   = 89
	OpCPUXorAssign   = 90
	OpCPUShlAssign   = 99
	OpCPUShrAssign   = 99
	OpCPUDefine      = 114 // base from fit; per-LHS added in handler
	OpCPUIncInt      = 81  // int inc (80.8 ns)
	OpCPUIncFloat    = 188 // float64 inc (187.6 ns)
	OpCPUDecInt      = 81  // int dec (80.9 ns)
	OpCPUDecFloat    = 189 // float64 dec (189.3 ns)

	/* Decl operators */
	OpCPUValueDecl = 197
	OpCPUTypeDecl  = 143

	/* Loop (sticky) operators (>= 0xD0) */
	OpCPUSticky            = 1 // not a real op
	OpCPUBody              = 73
	OpCPUForLoop           = 48  // base from fit; per-heap-var added in handler
	OpCPURangeIter         = 232 // base from a key-only fit; a range reading the element pays ArrayValue.Copy
	OpCPURangeIterString   = 78  // flat (called once per rune)
	OpCPURangeIterMap      = 73  // flat (called once per entry)
	OpCPURangeIterArrayPtr = 239
	OpCPUReturnCallDefers  = 215 // per-defer, sans block creation (now in acquireBlock); ~205-225 measured (was 724)

	// Per-N slope constants for parameterized ops.
	// Each value is the CPU gas cost per unit of the parameter N.
	// 1 gas = 1 ns on reference hardware.
	OpCPUSlopeDefine          = 79  // per LHS variable (fit: 79.2)
	OpCPUSlopeAssign          = 86  // per LHS variable (fit: 86.2)
	OpCPUSlopeMapLit          = 335 // per map entry (fit: 335.0)
	OpCPUSlopeArrayLit        = 35  // per element (max of int=32.9, keyed=34.5, uint8=6.4; refit, see pr6504_copy_element_gas.md)
	OpCPUSlopeSliceLit        = 28  // per element (fit: 28.5)
	OpCPUSlopeSliceLit2       = 31  // per alloc size (fit: 31.4)
	OpCPUSlopeStructLit       = 46  // per field (max of unnamed=28.2, named=45.6; refit, see pr6504_copy_element_gas.md)
	OpCPUSlopeFuncLit         = 34  // per capture (fit: 34.0)
	OpCPUSlopeCallParam       = 53  // per param in OpCall (fit: 52.5)
	OpCPUSlopeCallCapture     = 34  // per capture in OpCall (fit: 34.3)
	OpCPUSlopeForLoopHeap     = 97  // per heap var copied (fit: 96.5)
	OpCPUSlopeTypeAssertIface = 355 // per interface method (max of TypeAssert1=348.9, TypeAssert2=355.3)
	OpCPUSlopeConvertStrRunes = 23  // per char string→runes (fit: 23.4)
	OpCPUSlopeConvertRunesStr = 8   // per rune runes→string (fit: 8.1)
	OpCPUSlopeConvertBytesStr = 4   // per byte bytes→string; same memcpy OpCPUSlopeCopyPrimitive prices
	OpCPUSlopeStructType      = 30  // per field (fit: 30.1)
	OpCPUSlopeInterfaceType   = 27  // per method (fit: 26.6)
	OpCPUSlopeFuncType        = 22  // per param+result (fit: 22.3)
	OpCPUSlopeValueDecl       = 43  // per field/element (fit: 42.9)
	OpCPUSlopeEvalNameExpr    = 4   // per block depth hop (fit: 3.6)
	OpCPUSlopeSelectorIface   = 5   // per interface method (fit: 4.73)

	// Closure-capture stack scan (findFirstClosure), at preprocess.
	// Read from BenchmarkFindFirstClosure: max 95% upper ns/frame over all
	// cases, rounded up. Dev-box fit (closurescan_bench_m5_arm64.txt,
	// machine factor 2.1): 4.29 reference-ns (depth 1, not found).
	OpCPUSlopePreprocessClosureScan = 5 // per block-stack frame scanned
	// Closure capture added by addHeapCapture, at preprocess: the ~name
	// define, its map entries and the garbage they leave. Read from
	// BenchmarkClosureCapture: max over all cases of the 95% upper
	// ns/capture less the block growth OpCPUSlopePreprocessCaptureGrowCopy
	// prices. Dev-box fit (closurecapture_bench_7840u_amd64.txt, machine
	// factor 1.52): 2486 reference-ns (60000 names, depth 8), rounded up.
	OpCPUSlopePreprocessClosureCapture = 2500 // per capture added
	// Block slot copied when a capture grows the closure's block
	// (growBlockValues), at preprocess: the copy, the new block's zeroing
	// and the garbage left behind. Read from BenchmarkGrowBlockValues: max
	// 95% upper ns/slot over all cases. Dev-box fit
	// (closurecapture_bench_7840u_amd64.txt, machine factor 1.52): 24.8
	// reference-ns (512 slots).
	OpCPUSlopePreprocessCaptureGrowCopy = 25 // per slot copied
	// Interface-satisfaction BFS (embedWalk), at preprocess and runtime.
	// Read from BenchmarkOpEmbedWalk by cmd/calibrate/gen_analysis.py
	// (SECTION 2b), picks at MaxEmbedDepth = 8, rounded up so all are floors.
	// Dev-box fit (embedwalk_bench_m5_arm64.txt, machine factor 2.1):
	// expand 161, scan 24.2, trail/hop 131.5 reference-ns.
	OpCPUSlopeEmbedExpand   = 200 // embedWalk: per embedded type added to a level (built once per walk)
	OpCPUSlopeEmbedScan     = 25  // embedWalk: per level entry scanned, per name looked up
	OpCPUSlopeEmbedTrailHop = 135 // embedWalk: per hop of a found name's trail, once per hit
	// Readonly walk (TypedValue.IsReadonlyBy) heap-item step: ceil(3 x
	// 191.73), the worst 95% upper ns/step of BenchmarkShallowReadonlyStep
	// with a 3x allowance for the reference box's unmeasured DRAM latency;
	// see readonlystep_bench_m5_arm64.txt.
	OpCPUSlopeReadonlyStep = 576 // per heap-item step after the first
	// TODO: OpCPUSlopeBytesCmp is an arbitrary number; needs benchmarking.
	OpCPUSlopeBytesCmp = 1 // per-byte cost for string and []byte comparisons (hardware-optimized memcmp)

	// OpCPUSlopeCopyPrimitive: per-byte-or-Uint8-element for raw memcpy,
	// copyDataToList/copyListToData helpers, and ArrayValue.Copy of a byte
	// array. Calibrated to the slower helper (~2 ns/elem M2 → ~4 ns/elem Xeon
	// 8168).
	OpCPUSlopeCopyPrimitive = 4 // per byte/Uint8 element
	// OpCPUSlopeCopyElement: per-TypedValue for the general realm-tracked
	// copy path — each element append and copy move with Copy, and each
	// element or field ArrayValue.Copy and StructValue.Copy duplicate — and
	// for each zero value fillDefaultList and fillDefaultStructFields write.
	// Under-charges the RefValue case where Copy hits the store; that
	// worst-case is paid via store gas when the store loads the object.
	OpCPUSlopeCopyElement = 40 // per element
	// OpCPUSlopeEnterCrossing: per call frame visited by the
	// doOpEnterCrossing ancestor walk. gas = depth * slope.
	// The walk visits each frame at most once (single cursor pass over
	// m.Frames), so cost is linear in the call depth reached. Per visit
	// this is dearer than the superseded quadratic schedule's implied
	// 1.2 gas/visit: that walk re-read the same few frames out of L1,
	// whereas one pass streams a distinct 264-byte Frame per step.
	// Fit: 1.45 ns/frame from BenchmarkOpEnterCrossing_1..1000 (intercept
	// ~580ns), measured on a host that reproduces the recorded M2 baseline
	// for this same benchmark (0.55 vs 0.60 ns/visit on the superseded
	// quadratic walk), so it reads on the M2 basis. Scaled by the
	// documented 1.8-1.95x M-to-Xeon factor that gives 2.6-2.8 ns/frame on
	// the Xeon 8168 reference, rounded up so as not to undercharge.
	OpCPUSlopeEnterCrossing = 3

	// BigInt per-kilobit slopes: gas = bits * slope / 1024.
	// Linear ops (Add/Sub/Band/Bor/Xor/Bandn/Uneg/Uxor/Inc/Dec/Eql/Lss).
	OpCPUSlopeBigIntAdd   = 46 // fit: 0.0449 ns/bit * 1024 = 46.0
	OpCPUSlopeBigIntSub   = 68 // fit: 0.0664 ns/bit * 1024 = 68.0
	OpCPUSlopeBigIntBand  = 58 // fit: 0.0562 ns/bit * 1024 = 57.6
	OpCPUSlopeBigIntBor   = 59 // fit: 0.0581 ns/bit * 1024 = 59.5
	OpCPUSlopeBigIntXor   = 69 // fit: 0.0671 ns/bit * 1024 = 68.7
	OpCPUSlopeBigIntBandn = 68 // fit: 0.0669 ns/bit * 1024 = 68.5
	OpCPUSlopeBigIntUneg  = 43 // fit: 0.0422 ns/bit * 1024 = 43.2
	OpCPUSlopeBigIntUxor  = 46 // fit: 0.0446 ns/bit * 1024 = 45.6
	OpCPUSlopeBigIntInc   = 62 // fit: 0.0604 ns/bit * 1024 = 61.9
	OpCPUSlopeBigIntDec   = 62 // fit: 0.0606 ns/bit * 1024 = 62.1
	OpCPUSlopeBigIntEql   = 10 // fit: 0.0097 ns/bit * 1024 = 9.9
	OpCPUSlopeBigIntLss   = 9  // fit: 0.0089 ns/bit * 1024 = 9.1
	// Quadratic: gas = (bits/32) * (bits/32) * slope / 32.
	// Fit includes both same-width and cross-width benchmarks.
	// Cross-width ops (e.g. 4096÷64) are cheaper per Q-unit than same-width,
	// pulling the fit coefficient below the same-width-only value (~4).
	// NOTE: small operands (<128 bits) are undercharged because the quadratic
	// term rounds to 0 in integer math. A minimum BigInt overhead would fix this.
	OpCPUSlopeBigIntMulQ = 4 // per lb*rb/32 (fit: 3.83, R²=0.99, same+cross width)
	OpCPUSlopeBigIntQuoQ = 4 // per lb*rb/32 (fit: 3.59, R²=0.54, same+cross width)
	OpCPUSlopeBigIntRemQ = 3 // per lb*rb/32 (fit: 3.40, R²=0.52, same+cross width)
	// Shift ops: Shl charges per-kilobit of shift amount (output growth).
	// Shr charges per-kilobit of input bit width.
	OpCPUSlopeBigIntShl = 39 // fit: 0.038 ns/bit * 1024 = 38.9
	OpCPUSlopeBigIntShr = 51 // fit: 0.0498 ns/bit * 1024 = 51.0 (abs of negative fit)

	// BigDec per-digit slopes: gas = digits * slope / 100.
	OpCPUSlopeBigDecAdd  = 375 // fit: 3.7522 ns/digit * 100 = 375.2
	OpCPUSlopeBigDecSub  = 20  // fit: 0.2031 ns/digit * 100 = 20.3
	OpCPUSlopeBigDecUneg = 13  // fit: 0.1279 ns/digit * 100 = 12.8
	OpCPUSlopeBigDecInc  = 372 // fit: 3.7230 ns/digit * 100 = 372.3
	OpCPUSlopeBigDecDec  = 371 // fit: 3.7058 ns/digit * 100 = 370.6
	// Quadratic: gas = (digits/10)^2 * slope / 10.
	// Mul: 0.005875 ns/digit^2. slope = 0.005875 * 1000 = 5.875 → 6.
	OpCPUSlopeBigDecMulQ = 6 // per (digits/10)^2 / 10
	// Quo: 0.001353 ns/digit^2. slope = 0.001353 * 1000 = 1.353 → 1.
	OpCPUSlopeBigDecQuoQ = 1 // per (digits/10)^2 / 10

	// Quadratic charge for the O(n^2) parse of a big numeric literal in
	// doOpEval (INT big.Int.SetString; FLOAT parseBigdecLiteral), applied
	// before the parse so a huge literal OOGs first:
	// gas = (digits/10)^2 * slope / 10.
	//
	// Both values are local estimates, not reference-HW fits. Two-point fit of
	// BenchmarkOpEval_BigIntLit_* / BigDecLit_* over 16000->64000 digits
	// (M1 Pro, go1.25.9, ns/op(pure)) gives local slopes ~0.8-1.1 (INT) and
	// ~1.6-1.9 (FLOAT); scaled by a measured M->Xeon factor of 1.8-1.95x that
	// implies ~1.4-2.1 and ~2.9-3.7 on the reference box. So 4 sits above its
	// estimate, while 2 sits at the top of its own: INT is priced at about its
	// measured cost, not conservatively. Derivation, caveats and the basis
	// rules are in the ADR -- read it before changing either number.
	//
	// TODO(calibration): these are the only two slopes in this block without a
	// native reference-HW fit. On the gas-table reference box run:
	//   for n in 1000 4000 16000 64000; do   # fitted series
	//     for b in BigIntLit BigDecLit; do
	//       go test -run='^$' -bench="^BenchmarkOpEval_${b}_${n}$" \
	//         -benchtime=2s -count=5 ./gnovm/pkg/gnolang/
	//     done
	//   done
	//   for n in 16000 64000; do             # controls, these two sizes only
	//     for b in BigIntLitHex BigDecLitInt; do
	//       go test -run='^$' -bench="^BenchmarkOpEval_${b}_${n}$" \
	//         -benchtime=2s -count=5 ./gnovm/pkg/gnolang/
	//     done
	//   done
	// One benchmark per process is not optional: run together, they inflated
	// BigIntLit_64000 by ~2x. No build tag needed.
	OpCPUSlopeBigIntSetString = 2 // INT big.Int.SetString
	// FLOAT is 2x INT because parseBigdecLiteral does ~2x the work, measured.
	// The MantExp > ratOverflowBits guard bounds the parsed value's
	// *magnitude*, not the literal's length: a frac-shaped literal like
	// 1.999...9 stays near 1 in magnitude however long it is, so the guard
	// never fires and big.Rat.SetString runs on the full mantissa on top of
	// big.ParseFloat. (Int-shaped 999...9 crosses the guard at 1234 digits and
	// skips the Rat pass.) BenchmarkOpEval_BigDecLit_* vs BigDecLitInt_*
	// isolates that second pass at ~2x, holding to the ~750K delivery ceiling.
	// So 4 is the calibrated ratio, NOT headroom -- do not lower it to match
	// big.ParseFloat timed on its own, which sees only half the op.
	OpCPUSlopeBigDecParse = 4

	// ComputeMapKey per-call constant: bookkeeping cost of one
	// ComputeMapKey invocation (header bytes, type-ID append, switch
	// dispatch). Recursive paths (array of element type, struct) charge
	// this for every child call. Calibrated from BenchmarkComputeMapKey_*
	// ns/op(pure) ~45-80 ns on Xeon-equivalent hardware.
	OpCPUComputeMapKey = 80
	// ComputeMapKey per-byte slope: charged on the total number of bytes
	// appended to the per-call buffer, covering every O(N) work path
	// uniformly — TypeID prefix, byte-array fast path (ArrayType with
	// av.Data != nil), StringType primitive path, brackets/separators,
	// uvarint length headers, and the parent loop's re-copy of each
	// child's mk. Without this the cost of hashing a multi-MB key, or a
	// type with a long TypeID, would be paid as a single OpCPUComputeMapKey
	// (the DoS vector closed by GHSA-m7rp-96x5-hvpx).
	// gas = bytes * slope / 10. Calibrated to the asymptotic per-byte memcpy
	// throughput of ~0.36–0.40 ns/byte Xeon-equivalent (large-N regime
	// from BenchmarkComputeMapKey_Bytes); the per-call constant absorbs
	// the constant-overhead portion that dominates at small N.
	OpCPUSlopeComputeMapKeyByte = 4 // per byte/10
)

//----------------------------------------
// main run loop.

func (m *Machine) Run(st Stage) {
	m.Stage = st
	if bm.OpsEnabled {
		defer bm.FinishRun()
	}
	if bm.NativeEnabled {
		defer bm.FinishNative()
	}

	// Iterative exception recovery: catch Go-level *Exception panics and
	// convert them to the cooperative pushPanic path without recursion.
	for {
		caught := m.runOnce()
		if caught == nil {
			return
		}
		if caught.Stacktrace.IsZero() {
			caught.Stacktrace = m.Stacktrace()
		}
		m.pushPanic(caught.Value)
	}
}

// runOnce executes the op loop until it completes (OpHalt) or a Go-level
// *Exception panic is caught. Returns the caught exception, or nil if the
// loop completed normally. Non-Exception panics are re-raised.
func (m *Machine) runOnce() (caught *Exception) {
	// Anchors never span an op, so the depth on entry is the depth every
	// op must return to. An op that panics part-way through a fill would
	// otherwise leave its buffer anchored forever, and a recovered panic
	// in a loop would grow the anchor list without bound.
	anchorDepth := m.Alloc.AnchorDepth()
	defer func() {
		r := recover()
		if r == nil {
			if debugAssert && m.Alloc.AnchorDepth() != anchorDepth {
				panic("runOnce: unbalanced Allocator anchor — every PushAnchor needs a PopAnchor on the op's normal path")
			}
			return
		}
		// Release anchors the panicking op left behind, whatever the
		// panic is: the buffer is unreachable now, and a recovered panic
		// inside a loop would otherwise grow the anchor list per iteration.
		m.Alloc.TruncateAnchors(anchorDepth)
		if ex, ok := r.(*Exception); ok {
			caught = ex
		} else if rc, ok := r.(copyRefusalError); ok {
			caught = &Exception{Value: typedString(string(rc))}
		} else {
			panic(r)
		}
	}()

	for {
		if m.Debugger.enabled {
			m.Debug()
		}
		op := m.PopOp()
		if bm.Enabled {
			bm.SwitchOpCode(byte(op))
		}
		// TODO: this can be optimized manually, even into tiers.
		switch op {
		/* Control operators */
		case OpHalt:
			m.incrCPU(OpCPUHalt)
			if bm.Enabled {
				bm.StopOpCode()
			}
			return
		case OpNoop:
			m.incrCPU(OpCPUNoop)
			continue
		case OpExec:
			m.incrCPU(OpCPUExec)
			m.doOpExec(op)
		case OpPrecall:
			m.doOpPrecall()
		case OpEnterCrossing:
			m.incrCPU(OpCPUEnterCrossing)
			m.doOpEnterCrossing()
		case OpCall:
			m.incrCPU(OpCPUCall)
			m.doOpCall()
		case OpCallNativeBody:
			// Per-native gas is charged inside doOpCallNativeBody via
			// chargeNativeGas (uses the calibrated table or, for natives
			// not in the table, falls back to OpCPUCallNativeBody flat).
			m.doOpCallNativeBody()
		case OpReturn:
			m.incrCPU(OpCPUReturn)
			m.doOpReturn()
		case OpReturnAfterCopy:
			m.incrCPU(OpCPUReturnAfterCopy)
			m.doOpReturnAfterCopy()
		case OpReturnFromBlock:
			m.incrCPU(OpCPUReturnFromBlock)
			m.doOpReturnFromBlock()
		case OpReturnToBlock:
			m.incrCPU(OpCPUReturnToBlock)
			m.doOpReturnToBlock()
		case OpReturnConvert:
			// Each conversion is charged inside convertValue.
			m.doOpReturnConvert()
		case OpDefer:
			m.incrCPU(OpCPUDefer)
			m.doOpDefer()
		case OpPanic1:
			panic("deprecated")
		case OpPanic2:
			m.incrCPU(OpCPUPanic2)
			m.doOpPanic2()
		case OpCallDeferNativeBody:
			// Per-native gas charged inside doOpCallDeferNativeBody.
			m.doOpCallDeferNativeBody()
		case OpGo:
			panic("goroutines are not yet supported")
		case OpSelect:
			panic("select is not yet supported")
		case OpSwitchClause:
			m.incrCPU(OpCPUSwitchClause)
			m.doOpSwitchClause()
		case OpSwitchClauseCase:
			m.incrCPU(OpCPUSwitchClauseCase)
			m.doOpSwitchClauseCase()
		case OpTypeSwitch:
			m.incrCPU(OpCPUTypeSwitch)
			m.doOpTypeSwitch()
		case OpIfCond:
			m.incrCPU(OpCPUIfCond)
			m.doOpIfCond()
		case OpPopValue:
			m.incrCPU(OpCPUPopValue)
			m.PopValue()
		case OpPopResults:
			m.incrCPU(OpCPUPopResults)
			m.PopResults()
		case OpPopBlock:
			m.incrCPU(OpCPUPopBlock)
			m.releaseBlock(m.PopBlock())
		case OpPopFrameAndReset:
			m.incrCPU(OpCPUPopFrameAndReset)
			m.PopFrameAndReset()
		/* Unary operators */
		case OpUpos:
			m.incrCPU(OpCPUUpos)
			m.doOpUpos()
		case OpUneg:
			m.incrCPU(OpCPUUneg)
			m.doOpUneg()
		case OpUnot:
			m.incrCPU(OpCPUUnot)
			m.doOpUnot()
		case OpUxor:
			m.incrCPU(OpCPUUxor)
			m.doOpUxor()
		case OpUrecv:
			panic("channel type is not yet supported")
		/* Binary operators */
		case OpLor:
			m.incrCPU(OpCPULor)
			m.doOpLor()
		case OpLand:
			m.incrCPU(OpCPULand)
			m.doOpLand()
		case OpEql:
			m.incrCPU(OpCPUEql)
			m.doOpEql()
		case OpNeq:
			m.incrCPU(OpCPUNeq)
			m.doOpNeq()
		case OpLss:
			m.incrCPU(OpCPULss)
			m.doOpLss()
		case OpLeq:
			m.incrCPU(OpCPULeq)
			m.doOpLeq()
		case OpGtr:
			m.incrCPU(OpCPUGtr)
			m.doOpGtr()
		case OpGeq:
			m.incrCPU(OpCPUGeq)
			m.doOpGeq()
		case OpAdd:
			m.doOpAdd()
		case OpSub:
			m.doOpSub()
		case OpBor:
			m.incrCPU(OpCPUBor)
			m.doOpBor()
		case OpXor:
			m.incrCPU(OpCPUXor)
			m.doOpXor()
		case OpMul:
			m.doOpMul()
		case OpQuo:
			m.doOpQuo()
		case OpRem:
			m.incrCPU(OpCPURem)
			m.doOpRem()
		case OpShl:
			m.incrCPU(OpCPUShl)
			m.doOpShl()
		case OpShr:
			m.incrCPU(OpCPUShr)
			m.doOpShr()
		case OpBand:
			m.incrCPU(OpCPUBand)
			m.doOpBand()
		case OpBandn:
			m.incrCPU(OpCPUBandn)
			m.doOpBandn()
		/* Expression operators */
		case OpEval:
			m.incrCPU(OpCPUEval)
			m.doOpEval()
		case OpBinary1:
			m.incrCPU(OpCPUBinary1)
			m.doOpBinary1()
		case OpIndex1:
			m.incrCPU(OpCPUIndex1)
			m.doOpIndex1()
		case OpIndex2:
			m.incrCPU(OpCPUIndex2)
			m.doOpIndex2()
		case OpSelector:
			m.doOpSelector()
		case OpSlice:
			m.incrCPU(OpCPUSlice)
			m.doOpSlice()
		case OpStar:
			m.incrCPU(OpCPUStar)
			m.doOpStar()
		case OpRef:
			m.incrCPU(OpCPURef)
			m.doOpRef()
		case OpTypeAssert1:
			m.incrCPU(OpCPUTypeAssert1)
			m.doOpTypeAssert1()
		case OpTypeAssert2:
			m.incrCPU(OpCPUTypeAssert2)
			m.doOpTypeAssert2()
		case OpStaticTypeOf:
			m.incrCPU(OpCPUStaticTypeOf)
			m.doOpStaticTypeOf()
		case OpCompositeLit:
			m.incrCPU(OpCPUCompositeLit)
			m.doOpCompositeLit()
		case OpArrayLit:
			m.incrCPU(OpCPUArrayLit)
			m.doOpArrayLit()
		case OpSliceLit:
			m.incrCPU(OpCPUSliceLit)
			m.doOpSliceLit()
		case OpSliceLit2:
			m.incrCPU(OpCPUSliceLit2)
			m.doOpSliceLit2()
		case OpFuncLit:
			m.incrCPU(OpCPUFuncLit)
			m.doOpFuncLit()
		case OpMapLit:
			m.incrCPU(OpCPUMapLit)
			m.doOpMapLit()
		case OpStructLit:
			m.incrCPU(OpCPUStructLit)
			m.doOpStructLit()
		case OpConvert:
			m.doOpConvert()
		case OpFuncHandle:
			m.incrCPU(OpCPUFuncLit)
			m.doOpFuncHandle()
		/* Type operators */
		case OpFieldType:
			m.incrCPU(OpCPUFieldType)
			m.doOpFieldType()
		case OpArrayType:
			m.incrCPU(OpCPUArrayType)
			m.doOpArrayType()
		case OpSliceType:
			m.incrCPU(OpCPUSliceType)
			m.doOpSliceType()
		case OpPointerType: // only the 0.10 forms `mut *T`, `mut Named`
			m.incrCPU(OpCPUPointerType)
			m.doOpMutType()
		case OpChanType:
			panic("channel type is not yet supported")
		case OpFuncType:
			m.incrCPU(OpCPUFuncType)
			m.doOpFuncType()
		case OpMapType:
			m.incrCPU(OpCPUMapType)
			m.doOpMapType()
		case OpStructType:
			m.incrCPU(OpCPUStructType)
			m.doOpStructType()
		case OpInterfaceType:
			m.incrCPU(OpCPUInterfaceType)
			m.doOpInterfaceType()
		/* Statement operators */
		case OpAssign:
			m.incrCPU(OpCPUAssign)
			m.doOpAssign()
		case OpAddAssign:
			m.incrCPU(OpCPUAddAssign)
			m.doOpAddAssign()
		case OpSubAssign:
			m.incrCPU(OpCPUSubAssign)
			m.doOpSubAssign()
		case OpMulAssign:
			m.incrCPU(OpCPUMulAssign)
			m.doOpMulAssign()
		case OpQuoAssign:
			m.incrCPU(OpCPUQuoAssign)
			m.doOpQuoAssign()
		case OpRemAssign:
			m.incrCPU(OpCPURemAssign)
			m.doOpRemAssign()
		case OpBandAssign:
			m.incrCPU(OpCPUBandAssign)
			m.doOpBandAssign()
		case OpBandnAssign:
			m.incrCPU(OpCPUBandnAssign)
			m.doOpBandnAssign()
		case OpBorAssign:
			m.incrCPU(OpCPUBorAssign)
			m.doOpBorAssign()
		case OpXorAssign:
			m.incrCPU(OpCPUXorAssign)
			m.doOpXorAssign()
		case OpShlAssign:
			m.incrCPU(OpCPUShlAssign)
			m.doOpShlAssign()
		case OpShrAssign:
			m.incrCPU(OpCPUShrAssign)
			m.doOpShrAssign()
		case OpDefine:
			m.incrCPU(OpCPUDefine)
			m.doOpDefine()
		case OpInc:
			m.doOpInc()
		case OpDec:
			m.doOpDec()
		/* Decl operators */
		case OpValueDecl:
			m.incrCPU(OpCPUValueDecl)
			m.doOpValueDecl()
		case OpTypeDecl:
			m.incrCPU(OpCPUTypeDecl)
			m.doOpTypeDecl()
		/* Loop (sticky) operators */
		case OpBody:
			m.incrCPU(OpCPUBody)
			m.doOpExec(op)
		case OpForLoop:
			m.incrCPU(OpCPUForLoop)
			m.doOpExec(op)
		case OpRangeIter:
			m.incrCPU(OpCPURangeIter)
			m.doOpExec(op)
		case OpRangeIterArrayPtr:
			m.incrCPU(OpCPURangeIterArrayPtr)
			m.doOpExec(op)
		case OpRangeIterString:
			m.incrCPU(OpCPURangeIterString)
			m.doOpExec(op)
		case OpRangeIterMap:
			m.incrCPU(OpCPURangeIterMap)
			m.doOpExec(op)
		case OpReturnCallDefers:
			m.incrCPU(OpCPUReturnCallDefers)
			m.doOpReturnCallDefers()
		default:
			panic(fmt.Sprintf("unexpected opcode %s", op.String()))
		}
		// No StopOpCode needed here — SwitchOpCode at the top
		// of the next iteration attributes this op's time.
	}
}

//----------------------------------------
// push pop methods.

func (m *Machine) PushOp(op Op) {
	if debug {
		m.Printf("+o %v\n", op)
	}

	m.Ops = append(m.Ops, op)
}

func (m *Machine) PopOp() Op {
	op := m.Ops[len(m.Ops)-1]
	if debug {
		m.Printf("-o %v\n", op)
	}
	if OpSticky <= op {
		// do not pop persistent op types.
	} else {
		m.Ops = m.Ops[:len(m.Ops)-1]
	}
	return op
}

func (m *Machine) ForcePopOp() {
	if debug {
		m.Printf("-o! %v\n", m.Ops[len(m.Ops)-1])
	}
	m.Ops = m.Ops[:len(m.Ops)-1]
}

// Offset starts at 1.
// DEPRECATED use PeekStmt1() instead.
func (m *Machine) PeekStmt(offset int) Stmt {
	if debug {
		if offset != 1 {
			panic("should not happen")
		}
	}
	return m.Stmts[len(m.Stmts)-offset]
}

func (m *Machine) PeekStmt1() Stmt {
	numStmts := len(m.Stmts)
	s := m.Stmts[numStmts-1]
	if bs, ok := s.(*bodyStmt); ok {
		return bs.Active
	} else {
		return m.Stmts[numStmts-1]
	}
}

func (m *Machine) PushStmt(s Stmt) {
	if debug {
		m.Printf("+s %v\n", s)
	}
	m.Stmts = append(m.Stmts, s)
}

func (m *Machine) PushStmts(ss ...Stmt) {
	if debug {
		for _, s := range ss {
			m.Printf("+s %v\n", s)
		}
	}
	m.Stmts = append(m.Stmts, ss...)
}

func (m *Machine) PopStmt() Stmt {
	numStmts := len(m.Stmts)
	s := m.Stmts[numStmts-1]
	if debug {
		m.Printf("-s %v\n", s)
	}
	if bs, ok := s.(*bodyStmt); ok {
		return bs.PopActiveStmt()
	}

	m.Stmts = m.Stmts[:numStmts-1]

	return s
}

func (m *Machine) ForcePopStmt() (s Stmt) {
	numStmts := len(m.Stmts)
	s = m.Stmts[numStmts-1]
	if debug {
		m.Printf("-s %v\n", s)
	}
	// TODO debug lines and assertions.
	m.Stmts = m.Stmts[:len(m.Stmts)-1]
	return
}

// Offset starts at 1.
func (m *Machine) PeekExpr(offset int) Expr {
	return m.Exprs[len(m.Exprs)-offset]
}

func (m *Machine) PushExpr(x Expr) {
	if debug {
		m.Printf("+x %v\n", x)
	}
	m.Exprs = append(m.Exprs, x)
}

func (m *Machine) PopExpr() Expr {
	numExprs := len(m.Exprs)
	x := m.Exprs[numExprs-1]
	if debug {
		m.Printf("-x %v\n", x)
	}
	m.Exprs = m.Exprs[:numExprs-1]
	return x
}

// Returns reference to value in Values stack.  Offset starts at 1.
func (m *Machine) PeekValue(offset int) *TypedValue {
	return &m.Values[len(m.Values)-offset]
}

// Returns a slice of the values stack.
// Use or copy the result, as well as the slice.
func (m *Machine) PeekValues(n int) []TypedValue {
	return m.Values[len(m.Values)-n : len(m.Values)]
}

// XXX delete?
func (m *Machine) PeekType(offset int) Type {
	return m.Values[len(m.Values)-offset].T
}

func (m *Machine) PushValueFromBlock(tv TypedValue) {
	if hiv, ok := tv.V.(*HeapItemValue); ok {
		tv = *fillValueTV(m.Store, &hiv.Value)
	}
	m.PushValue(tv)
}

func (m *Machine) PushValue(tv TypedValue) {
	if debug {
		m.Printf("+v %v\n", tv)
	}
	m.Values = append(m.Values, tv)
}

// Resulting reference is volatile.
func (m *Machine) PopValue() (tv *TypedValue) {
	tv = &m.Values[len(m.Values)-1]
	if debug {
		m.Printf("-v %v\n", tv)
	}
	m.Values = m.Values[:len(m.Values)-1]
	return tv
}

// Returns a slice of n values in the stack and decrements NumValues.
// NOTE: The results are on the values stack, so they must be copied or used
// immediately. If you need to use the machine before or during usage,
// consider using PopCopyValues().
// NOTE: the values are in stack order, oldest first, the opposite order of
// multiple pop calls.  This is used for params assignment, for example.
func (m *Machine) PopValues(n int) []TypedValue {
	popped := m.Values[len(m.Values)-n : len(m.Values)]
	m.Values = m.Values[:len(m.Values)-n]
	if debug {
		for i, tv := range popped {
			m.Printf("-vs[%d/%d] %v\n", i, n, tv)
		}
	}
	return popped
}

// Like PopValues(), but copies the values onto given slice.
func (m *Machine) PopCopyValues(res []TypedValue) {
	n := len(res)
	ptvs := m.PopValues(n)
	for i := range n {
		res[i] = ptvs[i].Copy(m.Alloc, m.Store)
	}
}

// Decrements NumValues by number of last results.
func (m *Machine) PopResults() {
	if debug {
		for range m.NumResults {
			m.PopValue()
		}
	} else {
		m.Values = m.Values[:len(m.Values)-m.NumResults]
	}
	m.NumResults = 0
}

// Pops values with index start or greater.
func (m *Machine) ReapValues(start int) []TypedValue {
	end := len(m.Values)
	rs := make([]TypedValue, end-start)
	copy(rs, m.Values[start:end])
	m.Values = m.Values[:start]
	return rs
}

func (m *Machine) PushBlock(b *Block) {
	if debug {
		m.Println("+B")
	}
	m.Blocks = append(m.Blocks, b)
}

func (m *Machine) PopBlock() (b *Block) {
	if debug {
		m.Println("-B")
	}
	numBlocks := len(m.Blocks)
	b = m.Blocks[numBlocks-1]
	m.Blocks = m.Blocks[:numBlocks-1]
	return b
}

// blockPoolLimit bounds Machine.blockPool. Deep enough to cover a burst of
// nested scope pops; small enough that an idle machine pins little memory.
const blockPoolLimit = 32

// blockPoolValueCap is the uniform Values capacity newPooledBlock gives the
// blocks it allocates, so a recycled block can serve most later acquires
// without a too-small miss. It is sized to max out Go 1.26's 576-byte size
// class: a scannable []TypedValue (40B/elem) over 512B gets an 8B malloc
// header, so the 576 class yields 576-8=568 usable bytes = 14 slots.
const blockPoolValueCap = 14

// acquireBlock returns a block recycled from the machine's pool when one with
// sufficient capacity is available, and otherwise falls back to
// Allocator.newPooledBlock. Used by the runtime ops creating scope and call
// blocks; package, file and preprocess blocks do not go through here.
//
// Gas reflects the work actually done and differs by path — deterministically,
// since the per-machine pool starts empty each run (Machine.Release):
//   - both paths charge OpCPUAcquireBlock for block setup/recover, plus any
//     heap items via initHeapItems;
//   - only the miss path charges allocation gas (newPooledBlock → AllocateBlock),
//     because a recycle reuses memory and performs no malloc.
//
// Misses over-size Values to blockPoolValueCap so the block can serve most
// later acquires without a too-small miss — the pool is a LIFO stack and
// acquireBlock only inspects the top block, so a too-small top would force a
// miss even when a larger block sits deeper.
func (m *Machine) acquireBlock(source BlockNode, parent *Block) *Block {
	numNames := int(source.GetNumNames())
	// Block setup/recover CPU, charged on both paths. Formerly folded into
	// the enclosing op (OpCPUCall); scope blocks never charged it at all.
	m.incrCPU(OpCPUAcquireBlock)
	n := len(m.blockPool)
	if n == 0 {
		return m.Alloc.newPooledBlock(source, parent)
	}
	b := m.blockPool[n-1]
	if cap(b.Values) < numNames {
		return m.Alloc.newPooledBlock(source, parent)
	}
	m.blockPool[n-1] = nil
	m.blockPool = m.blockPool[:n-1]
	// Recycled: no allocation gas — the block's memory is reused, so the
	// malloc the allocator models never happens. Only the setup CPU above
	// is charged (heap items, if any, are charged by initHeapItems).
	values := b.Values[:numNames]
	initHeapItems(m.Alloc, values, source)
	b.Source = source
	b.Values = values
	b.Parent = parent
	m.Alloc.stampPkgID(&b.ObjectInfo, nil)
	if debugAssert {
		// The block is live again; clear the release-time poison so its
		// pointers dereference normally (see PointerValue.assertBaseNotPoisoned).
		b.poisoned = false
	}
	return b
}

// releaseBlock returns a dead runtime scope or call block to the machine's
// pool, zeroed so that it retains no references. Callers must only pass
// blocks being discarded from the machine's block stack; with closures
// capturing heap items rather than blocks (see doOpFuncLit), such blocks
// cannot be referenced anymore, except for the cases skipped here:
//
//   - node-owned static blocks and long-lived file/package blocks, which
//     also travel on the block stack (RunStatement/Eval flows push static
//     blocks; file blocks are referenced by FuncValue.Parent);
//   - blocks with a finalized ObjectID (already persisted to realm
//     state) or marked new-real (reachable from the realm graph and
//     pending an ObjectID at finalize), as insurance against aliasing
//     with live realm state;
//   - anything discarded while a panic is unwinding (cheap conservatism;
//     the exception path is cold).
//
// The finalized check (rather than !IsZero) is what lets the pool fire
// during realm execution: stampPkgID sets PkgID at allocation, so every
// realm-allocated block has a non-zero ObjectID, but only finalized
// blocks (NewTime != 0) are actually persisted. The IsNewReal check
// covers the mid-transaction window where a block has been marked
// reachable from the realm graph but assignNewObjectID has not yet run
// (GetIsReal is just IsFinalized, so it would not catch that window).
// Runtime scope/call blocks never enter that state — they are not
// reachable from realm storage (closures capture heap items, not blocks)
// — so this is belt-and-suspenders, not a hot exclusion.
//
// Deferred calls do not pin their origin block: a Defer records only its
// callable, args and source (it resolves its scope from FuncValue.GetParent
// plus copied Captures at execution), so a popped block referenced by a
// pending defer is provably dead like any other.
func (m *Machine) releaseBlock(b *Block) {
	// exclusion conditions:
	// pool over capacity, panicking, or cap(values) not exactly the uniform
	// pooled capacity. Oversized blocks (numNames > blockPoolValueCap) are
	// dropped whole to the Go GC rather than pooled: pooling them would pin
	// their oversized backing array (and any values in its tail slots, beyond
	// the re-sliced cap) for the machine's lifetime while serving at most
	// blockPoolValueCap slots.
	if len(m.blockPool) >= blockPoolLimit ||
		m.Exception != nil ||
		cap(b.Values) != blockPoolValueCap {
		return
	}
	// exclude if we detect that block is stored
	switch b.Source.(type) {
	case nil, RefNode, *FileNode, *PackageNode:
		return
	}
	if b.Source.GetStaticBlock().GetBlock() == b {
		return
	}
	if oi := b.GetObjectInfo(); oi.ID.IsFinalized() || oi.GetIsNewReal() {
		return
	}
	values := b.Values[:blockPoolValueCap:blockPoolValueCap]
	clear(values)
	*b = Block{Values: values[:0]}
	if debugAssert {
		// Core invariant: a recycled block is provably dead — nothing that
		// outlives its pop from the block stack still points into it. This
		// holds by construction of escape analysis: every reference that can
		// outlive the scope (a captured local or an &-taken local) is routed
		// through a *HeapItemValue, a separate allocation that is never
		// pooled (see codaHeapDefinesByUse and GetPointerToMaybeHeapDefine),
		// so no live pointer ever has Base == b.
		//
		// Enforced empirically from both ends: poisoning the block here turns
		// a followed stale pointer into a panic in PointerValue.Deref/Assign2
		// rather than silent corruption, and GarbageCollect asserts that its
		// recount never reaches a pooled block (a reference-path-agnostic
		// check for anything that re-pins a dead block).
		b.poisoned = true
	}
	m.blockPool = append(m.blockPool, b)
}

// releaseBlocksFrom releases all blocks at stack index n and above into the
// pool and truncates the block stack to n. It replaces direct
// `m.Blocks = m.Blocks[:n]` truncations.
func (m *Machine) releaseBlocksFrom(n int) {
	for _, b := range m.Blocks[n:] {
		m.releaseBlock(b)
	}
	m.Blocks = m.Blocks[:n]
}

// The result is a volatile reference in the machine's type stack.
// Mutate and forget.
func (m *Machine) LastBlock() *Block {
	return m.Blocks[len(m.Blocks)-1]
}

// Pushes a frame with one less statement.
func (m *Machine) PushFrameBasic(s Stmt) {
	label := s.GetLabel()
	fr := Frame{
		Label:     label,
		Source:    s,
		NumOps:    len(m.Ops),
		NumValues: len(m.Values),
		NumExprs:  len(m.Exprs),
		NumStmts:  len(m.Stmts),
		NumBlocks: len(m.Blocks),

		numTraceCalls: m.numTraceCalls(),
	}
	if debug {
		m.Printf("+F %#v\n", fr)
	}
	m.Frames = append(m.Frames, fr)
}

// numTraceCalls returns how many frames on the stack a stacktrace lists.
func (m *Machine) numTraceCalls() int {
	if len(m.Frames) == 0 {
		return 0
	}
	return m.Frames[len(m.Frames)-1].numTraceCalls
}

// TODO: track breaks/panics/returns on frame and
// ensure the counts are consistent, otherwise we mask
// bugs with frame pops.
func (m *Machine) PushFrameCall(cx *CallExpr, fv *FuncValue, recv TypedValue, isDefer bool) {
	m.pushFrameCall(cx, fv, recv, PkgID{}, 0, isDefer, false, "", v3RONone)
}

// pushFrameCall is PushFrameCall for a method value: bindPID and bindScratch
// are the realm stamp and read-only stretch scratch of the frame that formed
// it (the BoundMethodValue's stamp), zero for a plain func or a plain x.M(...)
// call.
// recvUncopied: recv is a value receiver the caller copies after this call
// (copyCallRecv); it is looked at as that fresh copy would be.
// plainBindPkg: the package that formed fv as a method value through a
// plain interface, or "". plainEmbed: fv was reached through an embedded
// plain-interface field (resolveLazyBound).
func (m *Machine) pushFrameCall(cx *CallExpr, fv *FuncValue, recv TypedValue, bindPID PkgID, bindScratch uint32, isDefer, recvUncopied bool, plainBindPkg string, plainEmbed v3ROMode) {
	if cx.lentParams != nil {
		m.assertLentParams(cx.lentParams, fv, recv.IsDefined()) // before the callee's frame
	}
	withCross := cx.IsWithCross()
	numValues := 0
	if isDefer {
		// defer frame calls do not get their args and func from the
		// values stack (they were stored in fr.Defers).
		numValues = len(m.Values)
	} else {
		numValues = len(m.Values) - cx.NumArgs - 1
	}
	fr := Frame{
		Source:           cx,
		NumOps:           len(m.Ops),
		NumValues:        numValues,
		NumExprs:         len(m.Exprs),
		NumStmts:         len(m.Stmts),
		NumBlocks:        len(m.Blocks),
		Func:             fv,
		Receiver:         recv,
		NumArgs:          cx.NumArgs,
		IsVarg:           cx.Varg,
		LastPackage:      m.Package,
		LastRealm:        m.Realm,
		LastViewOnly:     m.viewOnly,
		LastViewRealm:    m.viewRealm,
		LastViewS3:       m.viewS3,
		LastScratch:      m.Alloc.scratch,
		LastViewHold:     m.Alloc.viewHoldID,
		LastCrossing:     m.curCrossing,
		LastV3ReadOnly:   m.v3ReadOnly,
		LastV3StoredOnly: m.v3StoredOnly,
		LastV3Epoch:      m.v3Epoch,
		WithCross:        withCross,
		DidCrossing:      false,
		Defers:           nil,
		IsDefer:          isDefer,
		LastException:    m.Exception,

		numTraceCalls: m.numTraceCalls(),
	}
	if fv.Name != "panic" {
		fr.numTraceCalls++
	}
	if debug {
		if m.Package == nil {
			panic("should not happen")
		}
	}
	if debug {
		m.Printf("+F %#v\n", fr)
	}
	// If m.Exception is the same as the last call frame's LastException,
	// there has been no new exceptions, so there is nothing for a defer
	// call to catch.
	pfr := m.PeekCallFrame(1)
	if isDefer && m.Exception == pfr.LastException {
		m.Exception = nil
	}
	var callerEnclosing string
	if pfr != nil {
		callerEnclosing = pfr.enclosingPkg
	}

	// NOTE: fr cannot be mutated from hereon, as it is a value.
	// If it must be mutated after append, use m.LastFrame() instead.
	m.Frames = append(m.Frames, fr)

	// Set the package.
	// .Package always refers to the code being run,
	// and may differ from .Realm.
	pv := fv.GetPackage(m.Store)
	if pv == nil {
		panic(fmt.Sprintf("package value missing in store: %s", fv.PkgPath))
	}
	m.Package = pv

	v3Caller := fr.LastPackage
	if v3Caller != nil && v3Caller.PkgPath == uversePkgPath && pfr != nil && pfr.IsRevive {
		v3Caller = pfr.LastPackage
	}
	f := callFacts{cx: cx, fv: fv, pv: pv, withCross: withCross,
		realmPkg:    IsRealmPath(pv.PkgPath) || IsEphemeralPath(pv.PkgPath),
		last:        fr.LastPackage,
		enclosing:   callerEnclosing,
		recvSet:     recv.IsDefined(),
		bindPID:     bindPID,
		bindScratch: bindScratch,
		plainBind:   plainBindPkg,
		plainEmbed:  plainEmbed,
		v3Checked:   isV3Call(m.Store, v3Caller, fv)}
	if !withCross && !fv.IsCrossing() && f.realmPkg {
		assertBorrowedRealm(pv.PkgPath, pv.GetRealm())
	} else if !withCross && !fv.IsCrossing() {
		// A /p/ or stdlib callee: what the receiver is and how it was reached.
		var oi *ObjectInfo
		if recv.IsDefined() && !(recvUncopied && isStructOrArrayValue(recv.V)) {
			if obj := recv.GetFirstObject(m.Store); obj != nil {
				oi = obj.GetObjectInfo()
			}
		}
		// A /p/ method borrows only when its own package owns the receiver;
		// borrowing an unrelated /p/ owner (e.g. evil's global holding a
		// trusted wrapper) would switch actor to evil and skip foreignLib.
		f.pOwned = oi != nil && !oi.ID.IsZero() && !oi.ID.PkgID.IsStdlibPkg() &&
			oi.ID.PkgID.IsImmutablePkg() && oi.ID.PkgID == pv.PkgID
		if f.pOwned {
			f.recvPID = oi.ID.PkgID
		}
		f.viaValue = recv.IsDefined()
		if sx, ok := cx.Func.(*SelectorExpr); ok && sx.Path.IsMethod() {
			f.viaIface = sx.Path.Type == VPInterface || sx.Path.Type == VPDerefInterface ||
				cx.printMethod
			f.viaValue = false
		}
	}
	cs := m.askCallStart(&f)
	switch cs.kind {
	case startNotCrossing:
		// since gno 0.9 cross type-checking makes this impossible.
		mrpath := "<no realm>"
		if m.Realm != nil {
			mrpath = m.Realm.Path
		}
		prpath := pv.PkgPath
		panic(fmt.Sprintf(
			refuseNotCrossing,
			prpath,
			fv.String(),
			mrpath,
		))
	case startExternalCur:
		// A crossing function reached by value from another realm.
		mrpath := "<no realm>"
		if m.Realm != nil {
			mrpath = m.Realm.Path
		}
		prpath := "<no realm>"
		if pv.Realm != nil {
			prpath = pv.Realm.Path
		}
		panic(fmt.Sprintf(
			refuseExternalCur,
			prpath,
			fv.String(),
			mrpath,
		))
	case startCross:
		r := pv.GetRealm()
		assertBorrowedRealm(pv.PkgPath, r)
		m.setRealm(r)
		m.setCrossing(&crossingCall{})
	default:
		m.applyCallStart(cs)
		if cs.kind == startKeep && !cs.byValue && !cs.borrow && !f.realmPkg && fr.LastPackage != nil {
			if pv.PkgPath == fr.LastPackage.PkgPath ||
				(IsStdlib(pv.PkgPath) && IsStdlib(fr.LastPackage.PkgPath)) {
				m.LastFrame().enclosingPkg = callerEnclosing
			} else if !f.viaIface && !f.viaValue && (f.recvSet || f.cx.GetAttribute(ATTR_NAMED_CALLEE) == true) {
				m.LastFrame().enclosingPkg = fr.LastPackage.PkgPath
			}
		}
	}
	// Another realm's code entered without crossing gets no write access to
	// the caller's read-only stretch: it starts afresh under view-only rules.
	if cs.kind == startCross || cs.kind == startReadOnly {
		m.v3ReadOnly = false
		m.v3StoredOnly = false
		m.v3Epoch = 0
		m.Alloc.v3Epoch = 0
	}
	switch m.decideV3ROMode(&f, cs, &fr, recv, isDefer) {
	case v3ROStrict:
		if !m.v3ReadOnly || m.v3StoredOnly {
			m.v3ReadOnly = true
			m.v3StoredOnly = false
			m.v3Epoch = nextScratch()
			m.Alloc.v3Epoch = m.v3Epoch
		}
	case v3ROStoredOnly:
		if !m.v3ReadOnly {
			m.v3ReadOnly = true
			m.v3StoredOnly = true
			m.v3Epoch = nextScratch()
			m.Alloc.v3Epoch = m.v3Epoch
		}
	}
}

// applyCallStart puts the machine in the mode decideCallStart answered.
func (m *Machine) applyCallStart(cs callStart) {
	switch cs.kind {
	case startWrite:
		m.setRealm(cs.realm)
	case startView:
		m.setViewOnly()
	case startReadOnly:
		m.enterReadOnly(cs.realm)
	}
	if cs.borrow {
		m.setRealm(cs.borrowTo)
	}
	if cs.byValue {
		m.enterReadOnlyByS3(m.Realm)
	}
}

// foreignLib reports whether fv's package is untrusted; .uverse is exempt.
// Standard library is trusted anywhere in the current realm's import tree.
// Through an interface or a closure (iface), other code is trusted only when
// the realm or caller (the package making the call) imports its package
// directly; a method value keeps the whole tree. The root is the current realm.
func (m *Machine) foreignLib(fv *FuncValue, caller string, iface bool) bool {
	return m.foreignLibWithEnclosing(fv, caller, "", iface)
}

func (m *Machine) foreignLibWithEnclosing(fv *FuncValue, caller, enclosing string, iface bool) bool {
	root, test := m.trustRoot()
	if !iface {
		caller = ""
		enclosing = ""
	}
	mm := &m.libMemo
	if mm.fv == fv && mm.root == root && mm.caller == caller && mm.enclosing == enclosing && mm.test == test && mm.iface == iface {
		return mm.foreign
	}
	foreign := fv.PkgPath != uversePkgPath
	if foreign {
		pn, ok := m.Store.GetBlockNodeSafe(PackageNodeLocation(root)).(*PackageNode)
		switch {
		case !ok:
			foreign = true
		case !iface || IsStdlib(fv.PkgPath):
			if test {
				foreign = !pn.testImportClosure(m.Store)[fv.PkgPath]
			} else {
				foreign = !pn.importClosure(m.Store)[fv.PkgPath]
			}
		default:
			foreign = !pn.directImports(test)[fv.PkgPath]
			if foreign && caller != root {
				if caller == fv.PkgPath {
					foreign = false
				} else if cn, ok := m.Store.GetBlockNodeSafe(PackageNodeLocation(caller)).(*PackageNode); ok {
					foreign = !cn.directImports(false)[fv.PkgPath]
				}
			}
			if foreign && enclosing != "" && enclosing != root && enclosing != caller {
				// The enclosing package lends its imports only when the realm
				// imports it directly; deeper, only its own methods are trusted.
				if enclosing == fv.PkgPath {
					foreign = false
				} else if pn.directImports(test)[enclosing] {
					if en, ok := m.Store.GetBlockNodeSafe(PackageNodeLocation(enclosing)).(*PackageNode); ok {
						foreign = !en.directImports(false)[fv.PkgPath]
					}
				}
			}
		}
	}
	mm.fv, mm.root, mm.caller, mm.enclosing, mm.test, mm.iface, mm.foreign = fv, root, caller, enclosing, test, iface, foreign
	return foreign
}

// trustRoot returns the realm whose import tree foreignLib consults and
// whether the call runs on behalf of a test file. The root is the current
// realm; only its own frames answer the test flag.
func (m *Machine) trustRoot() (string, bool) {
	root := ""
	if r := m.actingRealm(); r != nil {
		root = r.Path
	}
	// _test.gno files only run under the test runner, so on chain the test
	// flag is false and no frame is visited.
	if !m.TestMode {
		return root, false
	}
	for i := len(m.Frames) - 1; i >= 0; i-- {
		fr := &m.Frames[i]
		// Only the root realm's frames answer: another realm's test file
		// below a crossing call must not widen the root's trust.
		if fr.Func == nil || fr.Func.PkgPath != root {
			continue
		}
		if fname := m.funcFile(fr.Func); fname != "" {
			return root, IsTestFile(fname)
		}
	}
	return root, false
}

// funcFile reports the file fv was declared in. A closure carries no
// FileName, so it answers from the location of its FuncLit.
func (m *Machine) funcFile(fv *FuncValue) string {
	if fv.FileName != "" {
		return fv.FileName
	}
	if !fv.IsClosure || fv.Source == nil {
		return ""
	}
	src := fv.GetSource(m.Store)
	if src == nil {
		return ""
	}
	return src.GetLocation().File
}

// calledBy reports whether every frame from the call on top of the stack
// down to the nearest /r/- or /e/-declared one runs as pid. A borrowed /p/
// frame, another realm's closure or a view-only frame in between breaks it.
// Each frame visited costs OpCPUSlopeEnterCrossing, as in doOpEnterCrossing.
func (m *Machine) calledBy(pid PkgID) bool {
	var n int64
	defer func() { m.incrCPU(n * OpCPUSlopeEnterCrossing) }()
	rlm := m.Frames[len(m.Frames)-1].LastRealm
	for i := len(m.Frames) - 2; i >= 0; i-- {
		fr := &m.Frames[i]
		if fr.Func == nil {
			continue
		}
		n++
		if rlm == nil || rlm.ID != pid {
			return false
		}
		if IsRealmPath(fr.Func.PkgPath) || IsEphemeralPath(fr.Func.PkgPath) {
			return true
		}
		rlm = fr.LastRealm
	}
	return rlm != nil && rlm.ID == pid
}

func (m *Machine) PopFrame() Frame {
	numFrames := len(m.Frames)
	f := m.Frames[numFrames-1]
	if debug {
		m.Printf("-F %#v\n", f)
	}
	m.truncateFrames(numFrames - 1)

	return f
}

// jump to target frame, and
// set machine accordingly.
func (m *Machine) GotoJump(depthFrames, depthBlocks int) {
	if depthFrames >= len(m.Frames) {
		panic("should not happen, depthFrames exeeds total frames")
	}
	// pop frames if with depth not zero
	if depthFrames != 0 {
		// the last popped frame
		fr := m.Frames[len(m.Frames)-depthFrames]
		// pop frames
		m.truncateFrames(len(m.Frames) - depthFrames)
		// reset
		m.Ops = m.Ops[:fr.NumOps]
		m.Values = m.Values[:fr.NumValues]
		m.Exprs = m.Exprs[:fr.NumExprs]
		// NOTE: fr.NumStmts was captured before the outermost popped frame
		// pushed its bodyStmt, so truncating to it already drops every
		// popped loop's bodyStmt — no extra depthFrames pop is needed.
		// The GOTO handler (op_exec.go) then sets the final length from
		// the target block's bodyStmt.
		m.Stmts = m.Stmts[:fr.NumStmts]
		m.releaseBlocksFrom(fr.NumBlocks)
	}

	if depthBlocks >= len(m.Blocks) {
		panic("should not happen, depthBlocks exeeds total blocks")
	}
	// pop blocks: unlike stmts above, blocks do need this second pop —
	// depthBlocks counts scopes within the target frame (see findGotoLabel).
	m.releaseBlocksFrom(len(m.Blocks) - depthBlocks)
}

func (m *Machine) PopFrameAndReset() {
	fr := m.PopFrame()
	m.Ops = m.Ops[:fr.NumOps]
	m.Values = m.Values[:fr.NumValues]
	m.Exprs = m.Exprs[:fr.NumExprs]
	m.Stmts = m.Stmts[:fr.NumStmts]
	m.releaseBlocksFrom(fr.NumBlocks)
	m.PopStmt() // may be sticky
}

// restoreRealmState puts the machine back in the realm state fr's caller ran in.
func (m *Machine) restoreRealmState(fr *Frame) {
	m.setRealm(fr.LastRealm)
	m.viewOnly = fr.LastViewOnly
	m.viewS3 = fr.LastViewS3
	if fr.LastViewRealm != nil {
		m.viewRealm = fr.LastViewRealm
		m.Alloc.currentRealmID = fr.LastViewRealm.ID
		m.Alloc.currentRealmPath = fr.LastViewRealm.Path
	}
	m.Alloc.scratch = fr.LastScratch
	m.Alloc.viewHoldID = fr.LastViewHold
	m.v3ReadOnly = fr.LastV3ReadOnly
	m.v3StoredOnly = fr.LastV3StoredOnly
	m.v3Epoch = fr.LastV3Epoch
	m.Alloc.v3Epoch = fr.LastV3Epoch
	m.setCrossing(fr.LastCrossing)
}

// popFrameRestore pops a call frame while a panic unwinds and restores its
// caller's package and realm state, as PopFrameAndReturn does on a return.
// A view-only frame is no realm boundary, so the frame that recovers may
// have run under another state.
func (m *Machine) popFrameRestore() {
	fr := m.PopFrame()
	m.Package = fr.LastPackage
	m.restoreRealmState(&fr)
}

// TODO: optimize by passing in last frame.
func (m *Machine) PopFrameAndReturn() {
	fr := m.PopFrame()
	if debug {
		if !fr.IsCall() {
			panic("unexpected non-call (loop) frame")
		}
	}
	rtypes := fr.Func.GetType(m.Store).Results
	numRes := len(rtypes)
	m.Ops = m.Ops[:fr.NumOps]
	m.NumResults = numRes
	m.Exprs = m.Exprs[:fr.NumExprs]
	m.Stmts = m.Stmts[:fr.NumStmts]
	m.releaseBlocksFrom(fr.NumBlocks)
	// shift and convert results to typed-nil if undefined and not iface
	// kind.  and not func result type isn't interface kind.
	resStart := len(m.Values) - numRes
	for i := range numRes {
		res := m.Values[resStart+i]
		if res.IsUndefined() && rtypes[i].Type.Kind() != InterfaceKind {
			res.T = rtypes[i].Type
		}
		m.Values[fr.NumValues+i] = res
	}
	m.Values = m.Values[:fr.NumValues+numRes]
	m.Package = fr.LastPackage
	if fr.Source != nil {
		if line := fr.Source.GetLine(); line != 0 {
			m.Lastline = line
		}
	}
	hold, _ := m.Alloc.holdRealm()
	m.restoreRealmState(&fr)
	// Results handed to code with another hold are judged by the returning code.
	if after, _ := m.Alloc.holdRealm(); after != hold {
		for i := range numRes {
			res := &m.Values[fr.NumValues+i]
			*res = m.Alloc.stripDeep(*res, hold)
		}
	}
	if m.Exception != nil {
		// Inner defer exceptions replace the outer defer
		// ones.  You can still reach the previous exceptions
		// via m.Exception.Previous*.
	} else if fr.IsDefer {
		pfr := m.PeekCallFrame(1)
		m.Exception = pfr.LastException // may or may not be nil
	}
}

func (m *Machine) PeekFrameAndContinueFor() {
	fr := m.LastFrame()
	m.Ops = m.Ops[:fr.NumOps+1]
	m.Values = m.Values[:fr.NumValues]
	m.Exprs = m.Exprs[:fr.NumExprs]
	m.Stmts = m.Stmts[:fr.NumStmts+1]
	m.releaseBlocksFrom(fr.NumBlocks + 1)
	ls := m.PeekStmt(1).(*bodyStmt)
	ls.NextBodyIndex = ls.BodyLen
}

func (m *Machine) PeekFrameAndContinueRange() {
	fr := m.LastFrame()
	m.Ops = m.Ops[:fr.NumOps+1]
	m.Values = m.Values[:fr.NumValues+1]
	m.Exprs = m.Exprs[:fr.NumExprs]
	m.Stmts = m.Stmts[:fr.NumStmts+1]
	m.releaseBlocksFrom(fr.NumBlocks + 1)
	ls := m.PeekStmt(1).(*bodyStmt)
	ls.NextBodyIndex = ls.BodyLen
}

func (m *Machine) NumFrames() int {
	return len(m.Frames)
}

// NumCallFrames returns the number of named function call frames,
// excluding closure frames (func literals) and control-flow basic
// frames (for/range/switch where Func is nil). It is the stack size the
// native gas model bills getRealm against; use NumCallBoundaryFrames to
// count call boundaries, which is not the same thing.
func (m *Machine) NumCallFrames() int {
	count := 0
	for i := range m.Frames {
		fr := &m.Frames[i]
		if fr.Func != nil && !fr.Func.IsClosure {
			count++
		}
	}
	return count
}

// NumCallBoundaryFrames returns the number of frames that stand for a call
// boundary: every named function call, plus every func literal that was
// entered from outside its own realm. Control-flow basic frames (for/range/
// switch, where Func is nil) never count.
//
// A func literal is part of its caller's body for as long as it runs with its
// caller's storage authority, which is what lets a realm factor its own code
// into closures without changing how the call looks from outside. It stops
// being that the moment it runs with someone else's, because then it is a call
// made by another party, and counting it is the only thing that keeps the realm
// boundary visible in the count.
//
// The test is the storage realm on each side of the call, NOT the crossing
// flags and NOT the declaring package, both of which were tried and are wrong:
//
//   - A crossing func literal invoked without cross(), as `f(cur)` inside its
//     own realm, has DidCrossing set by installInheritedCur even though it
//     never left the realm. Invoked as `f(cross(cur))` it has WithCross set,
//     same realm. Gating on the flags makes a realm lose AssertOriginCall by
//     calling its own closure. Gating on them the other way lets a plain
//     non-crossing call into another realm's exported closure through, which
//     is a storage borrow and very much a realm change.
//   - The declaring package is wrong for a func literal in a /p/ package: it
//     has no storage of its own and borrows the caller's, so it is the
//     caller's code however different the two paths look.
//
// Walking outwards from the innermost frame, calleeRealm is the realm the
// frame's body ran in, and fr.LastRealm is the realm of whoever called it. A
// nil LastRealm means the call came from the message rather than from Gno
// code, so the frame is the one the message entered and counts like any other
// entry point.
// ownsItsStorage reports whether r is a realm that has storage of its own. A
// /p/ package does not: the Machine names it as the current realm while its
// code runs, but the borrow rule puts its writes in whoever called it, so it
// is the caller's code and a call into it is not a realm boundary. Without
// this, every func literal in a pure package reads as a foreign realm.
func ownsItsStorage(r *Realm) bool {
	return r != nil && (IsRealmPath(r.Path) || IsEphemeralPath(r.Path))
}

// sameRealm compares two realms by identity, tolerating either being nil. Paths
// rather than pointers: a realm can be reloaded from the store, and two values
// for one path have to read as one realm here or a frame looks like a boundary
// for no reason.
func sameRealm(a, b *Realm) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Path == b.Path
}

func (m *Machine) NumCallBoundaryFrames() int {
	count := 0
	calleeRealm := m.Realm
	for i := len(m.Frames) - 1; i >= 0; i-- {
		fr := &m.Frames[i]
		if fr.Func == nil {
			continue
		}
		// A realm's closure entered from another realm is a boundary even
		// though it runs read-only (no realm switch).
		foreignRealmCode := (IsRealmPath(fr.Func.PkgPath) || IsEphemeralPath(fr.Func.PkgPath)) &&
			fr.LastRealm != nil && fr.LastRealm.Path != fr.Func.PkgPath
		if !fr.Func.IsClosure || fr.LastRealm == nil || foreignRealmCode ||
			ownsItsStorage(calleeRealm) && !sameRealm(fr.LastRealm, calleeRealm) {
			count++
		}
		calleeRealm = fr.LastRealm
	}
	return count
}

// Returns the current frame.
func (m *Machine) LastFrame() *Frame {
	return &m.Frames[len(m.Frames)-1]
}

// MustPeekCallFrame returns the last call frame with an offset of n. It panics if the frame is not found.
func (m *Machine) MustPeekCallFrame(n int) *Frame {
	fr := m.peekCallFrame(n)
	if fr == nil {
		panic("frame not found")
	}
	return fr
}

// PeekCallFrame behaves the same as MustPeekCallFrame, but rather than panicking,
// returns nil if the frame is not found.
func (m *Machine) PeekCallFrame(n int) *Frame {
	return m.peekCallFrame(n)
}

// TODO: this function and PopUntilLastCallFrame() is used in conjunction
// spanning two disjoint operations upon return. Optimize.
// If n is 1, returns the immediately last call frame.
func (m *Machine) peekCallFrame(n int) *Frame {
	if n == 0 {
		panic("n must be positive")
	}
	for i := len(m.Frames) - 1; i >= 0; i-- {
		fr := &m.Frames[i]
		if fr.IsCall() {
			if n == 1 {
				return fr
			} else {
				n-- // continue
			}
		}
	}

	return nil
}

// Returns the last defer call frame or nil.
func (m *Machine) LastDeferCallFrame() *Frame {
	return &m.Frames[len(m.Frames)-1]
}

// pops the last non-call (loop) frames
// and returns the last call frame (which is left on stack).
func (m *Machine) PopUntilLastCallFrame() *Frame {
	for i := len(m.Frames) - 1; i >= 0; i-- {
		fr := &m.Frames[i]
		if fr.IsCall() {
			m.truncateFrames(i + 1)
			return fr
		}
	}
	return nil
}

// pops until revive (call) frame.
func (m *Machine) PopUntilLastReviveFrame() *Frame {
	for i := len(m.Frames) - 1; i >= 0; i-- {
		fr := &m.Frames[i]
		if fr.IsRevive {
			m.finalizeRevivedRealms(i)
			m.truncateFrames(i + 1)
			return fr
		}
	}
	return nil
}

// finalizeRevivedRealms saves the writes of a realm whose cross call revive
// unwinds when a frame left after it runs view-only in that realm: as on a
// borrow, that frame's return would have saved them, but a view-only one never does.
func (m *Machine) finalizeRevivedRealms(reviveIdx int) {
	viewed := func(r *Realm) (in bool) {
		for k := 0; k <= reviveIdx+1 && k < len(m.Frames); k++ {
			fr := &m.Frames[k]
			if k <= reviveIdx && fr.LastRealm == r {
				return false // a writable frame left saves them on its return
			}
			in = in || fr.LastViewOnly && fr.LastViewRealm == r
		}
		return in
	}
	var done []*Realm
	for j := len(m.Frames); j > reviveIdx; j-- {
		r := m.Realm
		if j < len(m.Frames) {
			r = m.Frames[j].LastRealm
		}
		if r == nil || r.ID.IsImmutablePkg() || !r.hasPendingMarks() ||
			slices.Contains(done, r) || !viewed(r) {
			continue
		}
		done = append(done, r)
		r.FinalizeRealmTransaction(m.Store, m.Alloc.s3Written)
	}
}

// Per-shape operand counts are mirrored in numStackValuesForPointer (below)
// and consumed by resolvePointer — keep all three in sync.
func (m *Machine) PushForPointer(lx Expr) {
	switch lx := lx.(type) {
	case *NameExpr:
		// no Lhs eval needed.
	case *IndexExpr:
		// evaluate Index
		m.PushExpr(lx.Index)
		m.PushOp(OpEval)
		// evaluate X
		m.PushExpr(lx.X)
		m.PushOp(OpEval)
	case *SelectorExpr:
		// evaluate X
		m.PushExpr(lx.X)
		m.PushOp(OpEval)
	case *StarExpr:
		// evaluate X (a reference)
		m.PushExpr(lx.X)
		m.PushOp(OpEval)
	case *CompositeLitExpr: // for *RefExpr e.g. &mystruct{}
		// evaluate lx.
		m.PushExpr(lx)
		m.PushOp(OpEval)
	default:
		panicIllegalPointerLHS(lx)
	}
}

// numStackValuesForPointer reports how many value-stack entries PushForPointer
// pushes for lx (and resolvePointer consumes). MUST stay in sync with both.
func numStackValuesForPointer(lx Expr) int {
	switch lx.(type) {
	case *NameExpr:
		return 0
	case *IndexExpr:
		return 2
	case *SelectorExpr, *StarExpr, *CompositeLitExpr:
		return 1
	default:
		panicIllegalPointerLHS(lx)
		return 0 // unreachable
	}
}

// Outlined so the switches above stay within the inlining budget.
func panicIllegalPointerLHS(lx Expr) {
	panic(fmt.Sprintf(
		"illegal assignment X expression type %v",
		reflect.TypeOf(lx),
	))
}

// Pop a pointer (for writing only).
func (m *Machine) PopAsPointer(lx Expr) PointerValue {
	pv, ro := m.PopAsPointer2(lx)
	if ro {
		m.refuseWrite(lx, pv.Base)
	}
	return pv
}

// The "tainted" wording in the message is historical; the failure is the
// cross-realm ownership check: the target is owned by a realm other than the
// one writing. Only a crossing call into the owner lines them up.
func (m *Machine) readonlyAccessPanic(x Expr, target Value) string {
	curPkg := ""
	if m.Package != nil {
		curPkg = m.Package.PkgPath
	}
	xs := userExprString(x, curPkg)
	if m.Package != nil && m.Package.PkgID.IsImmutablePkg() && !m.Package.PkgID.IsStdlibPkg() &&
		!m.viewHoldsOwn(target) {
		// /p/ code writing an object another realm owns: only that realm's
		// own functions may write it. Stdlib receivers never borrow.
		return refuseLibWrite + xs
	}
	if m.viewRealm != nil && m.viewS3 {
		// A function value called by value with no live loan.
		return m.viewRealm.Path + refuseByValue + xs
	}
	if m.viewRealm != nil {
		// The realm's own code, entered without crossing.
		return m.viewRealm.Path + refuseUncrossed + xs
	}
	return refuseTainted + xs
}

// viewHoldsOwn reports whether code running read-only or view-only writes
// target, an object of the realm it runs for: refused for that mode.
func (m *Machine) viewHoldsOwn(target Value) bool {
	obj, ok := target.(Object)
	if !m.viewOnly || !ok || obj == nil {
		return false
	}
	hold, ok := m.Alloc.holdRealm()
	return ok && hold.IsRealmPkg() && obj.GetObjectInfo().ID.PkgID == hold
}

// IsReadonly is the write-guard form, used at every mutation site
// (PopAsPointer2, uverse append/copy/delete, map assign). Returns false if
// m.Realm is nil (single user mode). Otherwise returns true iff:
//   - tv is a ref to (external) package path, or
//   - tv is a real object residing in external realm
//
// One own-package write exemption: STDLIB code may write its own
// stdlib-stamped data. Stdlib is transient-mutable (re-initialized each tx —
// e.g. math/rand's global RNG advancing p.lo/p.hi), and stdlib methods run
// with the caller's realm (borrow rule #2 is skipped for stdlib receivers),
// so without this a stdlib package mutating its own global would wrongly
// panic. Keyed on m.Package (the executing code), so an attacker can't
// trigger it; and NOT granted to /p/ — a /p/ package writing its own
// immutable global must still be blocked.
func (m *Machine) IsReadonly(tv *TypedValue) bool {
	return m.isReadonlyCheck(tv, true)
}

// isReadonlyPure is IsReadonly without s3Written/markViewWrite side effects,
// for pure-read checks (e.g. convertValue) that never mutate tv.
func (m *Machine) isReadonlyPure(tv *TypedValue) bool {
	return m.isReadonlyCheck(tv, false)
}

func (m *Machine) isReadonlyCheck(tv *TypedValue, recordWrite bool) bool {
	var ownPkgID PkgID
	if m.Package != nil && m.Package.PkgID.IsStdlibPkg() {
		ownPkgID = m.Package.PkgID
	}
	return m.isReadonly(tv, ownPkgID, recordWrite)
}

func (m *Machine) isReadonly(tv *TypedValue, ownPkgID PkgID, recordWrite bool) bool {
	//  m.Realm is nil → single user mode, nothing is readonly; unless
	//  view-only, where rid stays zero and every stored object is.
	var rid PkgID
	if m.Realm != nil {
		rid = m.Realm.ID
	} else if !m.viewOnly {
		return false
	}
	if m.v3ReadOnly {
		if m.TestMode && m.Package != nil && m.Package.PkgPath == TestingBasePkgPath {
			return false
		}
		if rv, ok := tv.V.(RefValue); ok && rv.PkgPath != "" {
			return ownPkgID.IsZero()
		}
		obj := scratchObject(m.Store, tv)
		if obj == nil {
			return false
		}
		if !obj.GetIsReal() && obj.GetObjectInfo().v3Epoch == m.v3Epoch {
			return false
		}
		if m.v3StoredOnly && m.unstoredV3Write(obj, recordWrite) {
			if recordWrite {
				m.recordS3Wrapper(tv)
			}
			return false
		}
		if !ownPkgID.IsZero() && obj.GetObjectID().PkgID == ownPkgID {
			return false
		}
		return true
	}
	//  - tv is scratch of the active read-only entry
	if m.viewOnly && m.scratchOwn(scratchObject(m.Store, tv)) {
		return false
	}
	//  - tv is a ref to package path
	if rv, ok := tv.V.(RefValue); ok && rv.PkgPath != "" {
		if rv.PkgPath == m.Package.PkgPath {
			return false // local package
		} else {
			return true // external package
		}
	}
	//  - by-value stretch: the read-only realm's own object, not finalized yet
	if m.viewOnly && m.viewS3 && m.unstoredWrite(scratchObject(m.Store, tv), recordWrite) {
		if recordWrite {
			m.recordS3Wrapper(tv)
		}
		return false
	}
	//  - read-only code may write an unreal heap item (IsReadonlyBy exempts
	//    it), but finalize refuses to store one it wrote.
	if recordWrite {
		if pv, ok := tv.V.(PointerValue); ok && m.viewOnly {
			if hiv, ok := pv.Base.(*HeapItemValue); ok && !hiv.GetIsReal() {
				m.markViewWrite(hiv)
			}
		}
	}
	//  - tv is a real object residing in external realm (unless it is the
	//    executing package's own data, stamped ownPkgID).
	return tv.IsReadonlyBy(m.Store, m.GasMeter, rid, ownPkgID)
}

// isExternalRealmCheck returns true if base is a real Object belonging to
// a different realm than m.Realm, for checks that have a Base (Block) rather
// than a TypedValue; recordWrite records a write by read-only code.
func (m *Machine) isExternalRealmCheck(base Value, recordWrite bool) bool {
	if m.Realm == nil && !m.viewOnly {
		return false
	}
	if m.v3ReadOnly {
		if m.TestMode && m.Package != nil && m.Package.PkgPath == TestingBasePkgPath {
			return false
		}
		obj, ok := base.(Object)
		if !ok {
			return false
		}
		if !obj.GetIsReal() && obj.GetObjectInfo().v3Epoch == m.v3Epoch {
			return false
		}
		if m.v3StoredOnly && m.unstoredV3Write(obj, recordWrite) {
			return false
		}
		oid := obj.GetObjectID()
		if m.Package != nil && m.Package.PkgID.IsStdlibPkg() && oid.PkgID == m.Package.PkgID {
			return false
		}
		return true
	}
	obj, ok := base.(Object)
	if !ok {
		return false
	}
	if m.viewOnly && m.scratchOwn(obj) {
		return false
	}
	if recordWrite {
		if hiv, ok := base.(*HeapItemValue); ok && !hiv.GetIsReal() && m.viewOnly {
			m.markViewWrite(hiv) // before the zero-ID return: a /p/-made item has none
		}
	}
	oid := obj.GetObjectID()
	if oid.IsZero() {
		return false // transient (local var, unreal block)
	}
	// By-value stretch: the read-only realm's own object, not finalized yet.
	if m.viewOnly && m.viewS3 && m.unstoredWrite(obj, recordWrite) {
		return false
	}
	// An unreal HIV (heap wrapper for an escaping local) is not a realm-owned
	// slot, so it is exempt. A real one is gated like any object: a /p/-built
	// closure called while another realm is current runs view-only.
	if hiv, ok := base.(*HeapItemValue); ok && !hiv.GetIsReal() {
		return false // marked above when read-only
	}
	// Stdlib own-write exemption (mirrors IsReadonly): a stdlib package may
	// write its own stdlib-stamped package global (e.g. a top-level stdlib
	// function reassigning a global) even though it runs with the caller's
	// realm, since borrow rule #2 is skipped for stdlib receivers. Keyed on
	// m.Package (the executing code), so an attacker can't trigger it; NOT
	// granted to /p/ — a /p/ global stays immutable post-init.
	if m.Package != nil && m.Package.PkgID.IsStdlibPkg() && oid.PkgID == m.Package.PkgID {
		return false
	}
	return m.Realm == nil || oid.PkgID != m.Realm.ID
}

// resolvePointer resolves lx to a PointerValue from its lhsOperands (the values
// PushForPointer evaluated for lx) rather than popping them off the value stack
// itself — the caller supplies them, so this resolver has no stack side effects.
// lhsOperands are in stack order, oldest first: for an IndexExpr lhsOperands[0]
// is X and lhsOperands[1] is Index. ro reports a readonly/cross-realm violation.
// When forWrite is false (doOpRef), readonly checks never record s3Written.
// Shared by PopAsPointer2 (the stack wrapper), PopAsPointerRead, and doOpAssign.
func (m *Machine) resolvePointer(lx Expr, lhsOperands []TypedValue, forWrite bool) (pv PointerValue, ro bool) {
	switch lx := lx.(type) {
	case *NameExpr:
		switch lx.Type {
		case NameExprTypeNormal:
			lb := m.LastBlock()
			pv = lb.GetPointerTo(m.Store, lx.Path)
			ro = m.isExternalRealmCheck(pv.Base, forWrite)
		case NameExprTypeHeapUse:
			lb := m.LastBlock()
			pv = lb.GetPointerTo(m.Store, lx.Path)
			ro = m.isExternalRealmCheck(pv.Base, forWrite)
		case NameExprTypeHeapClosure:
			panic("should not happen")
		default:
			panic("unexpected NameExpr in resolvePointer")
		}
	case *IndexExpr:
		xv := &lhsOperands[0]
		iv := &lhsOperands[1]
		if xv.T.Kind() == MapKind {
			// For maps, GetPointerAtIndex unconditionally creates a new entry for
			// missing keys. Check readonly before this mutation.
			ro = m.isReadonlyCheck(xv, forWrite)
			if ro {
				// Ensure we always panic, without expecting the caller to do it.
				m.refuseWrite(lx, xv.V)
			}
			pv = xv.GetPointerAtIndex(m, m.Realm, m.Alloc, m.Store, iv)
		} else {
			pv = xv.GetPointerAtIndex(m, m.Realm, m.Alloc, m.Store, iv)
			ro = m.isExternalRealmCheck(pv.Base, forWrite)
		}
	case *SelectorExpr:
		xv := &lhsOperands[0]
		pv = xv.getPointerToFromTV(m.GasMeter, m.Alloc, m.Store, lx.Path, m.Package.PkgPath)
		if rv, ok := xv.V.(RefValue); ok && rv.PkgPath != "" {
			if rv.PkgPath != m.Package.PkgPath {
				ro = m.Realm != nil || m.viewOnly
			} else {
				ro = m.isExternalRealmCheck(pv.Base, forWrite)
			}
		} else {
			ro = m.isExternalRealmCheck(pv.Base, forWrite)
		}
	case *StarExpr:
		xv := &lhsOperands[0]
		var ok bool
		if pv, ok = xv.V.(PointerValue); !ok {
			if xv.V == nil {
				m.Panic(typedRuntimeError("runtime error: nil pointer dereference"))
			}
			panic("should not happen, not pointer nor nil")
		}
		if debugAssert {
			// The only branch whose Base does not come from the live block
			// chain (NameExpr) or from a non-Block value (Index/Selector/
			// CompositeLit): it is whatever the dereferenced pointer holds, so
			// it can name a block that has already left the block stack.
			// Assign2 and Deref carry the same check, but the compound
			// assignments and inc/dec write through pv.TV directly (see
			// op_assign.go, op_inc_dec.go), so `*p op= v` and `(*p)++` reach a
			// recycled block without passing through either. Compiled out
			// unless the debugAssert build tag is set.
			pv.assertBaseNotPoisoned()
		}
		ro = m.isReadonlyCheck(xv, forWrite)
	case *CompositeLitExpr: // for *RefExpr
		tv := lhsOperands[0]
		// Heap-slot wrapper is anonymous; nil t skips the
		// construction-time check. The contained composite literal
		// was already construction-time-checked at its own allocation.
		hv := m.Alloc.NewHeapItem(nil, tv)
		pv = PointerValue{
			TV:    &hv.Value,
			Base:  hv,
			Index: 0,
		}
		ro = false // always mutable; composite literals are freshly allocated (unreal) values not yet owned by any realm.
	default:
		panic("should not happen")
	}
	fillValueTV(m.Store, pv.TV)
	return
}

// Thin stack wrapper around resolvePointer: pops lx's operands off m.Values
// and resolves from them for a write.
func (m *Machine) PopAsPointer2(lx Expr) (pv PointerValue, ro bool) {
	return m.resolvePointer(lx, m.PopValues(numStackValuesForPointer(lx)), true)
}

// PopAsPointerRead resolves lx to a PointerValue for taking its address
// (&x, doOpRef) without recording s3Written side effects.
func (m *Machine) PopAsPointerRead(lx Expr) PointerValue {
	pv, _ := m.resolvePointer(lx, m.PopValues(numStackValuesForPointer(lx)), false)
	return pv
}

// for testing.
func (m *Machine) CheckEmpty() error {
	found := ""
	if len(m.Ops) > 0 {
		found = "op"
	} else if len(m.Values) > 0 {
		found = "value"
	} else if len(m.Exprs) > 0 {
		found = "expr"
	} else if len(m.Stmts) > 0 {
		found = "stmt"
	} else if len(m.Blocks) > 0 {
		for _, b := range m.Blocks {
			_, isPkg := b.GetSource(m.Store).(*PackageNode)
			if isPkg {
				// ok
			} else {
				found = "(non-package) block"
			}
		}
	} else if len(m.Frames) > 0 {
		found = "frame"
	} else if m.NumResults > 0 {
		found = ".NumResults != 0"
	}
	if found != "" {
		return fmt.Errorf("found leftover %s", found)
	} else {
		return nil
	}
}

func (m *Machine) PanicString(ex string) {
	m.Panic(typedString(ex))
}

// This function does go-panic.
// To stop execution immediately stdlib native code MUST use this rather than
// pushPanic().
// Some code in realm.go and values.go will panic(&Exception{...}) directly.
// Keep this code in sync with those calls.
// Note that m.Run() will fill in the stacktrace if it isn't present.
func (m *Machine) Panic(etv TypedValue) {
	// Construct a new exception.
	ex := &Exception{
		Value:      etv,
		Stacktrace: m.Stacktrace(),
	}
	// Panic immediately.
	panic(ex)
}

// pushPanic schedules VM panic unwinding instead of panicking in Go.
// If no call frame exists, it terminates via the unhandled-panic path.
// Callers must be doOp* handlers and return immediately after calling it.
func (m *Machine) pushPanic(etv TypedValue) {
	// Construct a new exception.
	ex := &Exception{
		Value:      etv,
		Stacktrace: m.Stacktrace(),
	}
	// Pop after capturing stacktrace.
	fr := m.PopUntilLastCallFrame()
	if fr == nil {
		// No call frame during package var init: nothing to unwind.
		m.Exception = ex.WithPrevious(m.Exception)
		panic(m.makeUnhandledPanicError())
	}
	// Link ex.Previous.
	if m.Exception == nil {
		// Recall the last m.Exception before frame.
		m.Exception = ex.WithPrevious(fr.LastException)
	} else {
		// Replace existing m.Exception with new.
		m.Exception = ex.WithPrevious(m.Exception)
	}

	m.PushOp(OpPanic2)
	m.PushOp(OpReturnCallDefers)
}

// Recover is the underlying implementation of the recover() function in the
// GnoVM. It returns nil if there was no exception to be recovered, otherwise
// it returns the [Exception], which also contains the value passed into panic().
func (m *Machine) Recover() *Exception {
	// The return value of recover is nil when **the goroutine is not
	// panicking** or recover was not called directly by a deferred
	// function.
	if m.Exception == nil {
		return nil
	}
	// The return value of recover is nil when the goroutine is not
	// panicking or **recover was not called directly by a deferred
	// function**.
	fr := m.PeekCallFrame(1) // this Recover() call.
	if fr.IsDefer {          // not **called directly**
		return nil
	}
	fr = m.PeekCallFrame(2) // what contained recover().
	if !fr.IsDefer {        // not **by a deferred function**
		return nil
	}
	// Suppose a function G defers a function D that calls recover and a
	// panic occurs in a function on the same goroutine in which G is
	// executing. When the running of deferred functions reaches D, the
	// return value of D's call to recover will be the value passed to the
	// call of panic.
	ex := m.Exception
	// If D returns normally, without starting a new panic, the panicking
	// sequence stops. In that case, the state of functions called between
	// G and the call to panic is discarded, and normal execution resumes.
	//
	// NOTE: recover() > m.Recover() will clear m.Exception but m.Exception
	// may become re-set during PopFrameAndReturn() (returning from a defer
	// call) to an older value when popping a frame with .LastException set
	// from doOpReturnCallDefers() > m.PushFrameCall(isDefer=true).
	m.Exception = nil
	return ex
}

//----------------------------------------
// inspection methods

func (m *Machine) Println(args ...any) {
	if debug {
		if enabled.Load() {
			_, file, line, _ := runtime.Caller(2) // get caller info
			caller := fmt.Sprintf("%-.12s:%-4d", path.Base(file), line)
			prefix := fmt.Sprintf("DEBUG: %17s: ", caller)
			s := prefix + strings.Repeat("|", len(m.Ops))
			fmt.Println(append([]any{s}, args...)...)
		}
	}
}

func (m *Machine) Printf(format string, args ...any) {
	if debug {
		if enabled.Load() {
			_, file, line, _ := runtime.Caller(2) // get caller info
			caller := fmt.Sprintf("%-.12s:%-4d", path.Base(file), line)
			prefix := fmt.Sprintf("DEBUG: %17s: ", caller)
			s := prefix + strings.Repeat("|", len(m.Ops))
			fmt.Printf(s+" "+format, args...)
		}
	}
}

func (m *Machine) String() string {
	if m == nil {
		return "Machine:nil"
	}
	// Calculate some reasonable total length to avoid reallocation
	// Assuming an average length of 32 characters per string
	var (
		vsLength         = len(m.Values) * 32
		ssLength         = len(m.Stmts) * 32
		xsLength         = len(m.Exprs) * 32
		bsLength         = 1024
		obsLength        = len(m.Blocks) * 32
		fsLength         = len(m.Frames) * 32
		exceptionsLength = m.Exception.NumExceptions() * 32
		totalLength      = vsLength + ssLength + xsLength + bsLength + obsLength + fsLength + exceptionsLength
	)
	var sb strings.Builder
	builder := &sb // Pointer for use in fmt.Fprintf.
	builder.Grow(totalLength)
	fmt.Fprintf(builder, "Machine:\n    Stage: %v\n    Op: %v\n    Values: (len: %d)\n", m.Stage, m.Ops[:len(m.Ops)], len(m.Values))
	for i := len(m.Values) - 1; i >= 0; i-- {
		fmt.Fprintf(builder, "          #%d %v\n", i, m.Values[i])
	}
	builder.WriteString("    Exprs:\n")
	for i := len(m.Exprs) - 1; i >= 0; i-- {
		fmt.Fprintf(builder, "          #%d %v\n", i, m.Exprs[i])
	}
	builder.WriteString("    Stmts:\n")
	for i := len(m.Stmts) - 1; i >= 0; i-- {
		fmt.Fprintf(builder, "          #%d %v\n", i, m.Stmts[i])
	}
	builder.WriteString("    Blocks:\n")
	for i := len(m.Blocks) - 1; i > 0; i-- {
		b := m.Blocks[i]
		if b == nil {
			continue
		}
		gen := builder.Len()/3 + 1
		gens := "@" // strings.Repeat("@", gen)
		if pv, ok := b.Source.(*PackageNode); ok {
			// package blocks have too much, so just
			// print the pkgpath.
			fmt.Fprintf(builder, "          %s(%d) %s\n", gens, gen, pv.PkgPath)
		} else {
			bsi := b.StringIndented("            ")
			fmt.Fprintf(builder, "          %s(%d) %s\n", gens, gen, bsi)
		}
		// Update b
		switch bp := b.Parent.(type) {
		case RefValue:
			fmt.Fprintf(builder, "            (block ref %v)\n", bp.ObjectID)
		}
	}
	builder.WriteString("    Blocks (other):\n")
	for i := len(m.Blocks) - 2; i >= 0; i-- {
		b := m.Blocks[i]
		if b == nil || b.Source == nil {
			continue
		}
		if _, ok := b.Source.(*PackageNode); ok {
			break // done, skip *PackageNode.
		} else {
			fmt.Fprintf(builder, "          #%d %s\n", i,
				b.StringIndented("            "))
		}
	}
	builder.WriteString("    Frames:\n")
	for i := len(m.Frames) - 1; i >= 0; i-- {
		fmt.Fprintf(builder, "          #%d %s\n", i, m.Frames[i])
	}
	if m.Realm != nil {
		fmt.Fprintf(builder, "    Realm:\n      %s\n", m.Realm.Path)
	}
	if m.Exception != nil {
		builder.WriteString("    Exception:\n")
		builder.WriteString("      ")
		m.Exception.Fprint(builder, m)
		builder.WriteByte('\n')
	}
	return builder.String()
}

func (m *Machine) ExceptionStacktrace() string {
	if m.Exception == nil {
		return ""
	}
	var builder strings.Builder
	last := m.Exception
	first := m.Exception
	var numPrevious int
	for ; first.Previous != nil; first = first.Previous {
		numPrevious++
	}
	builder.WriteString(first.StringWithStacktrace(m))
	if numPrevious >= 2 {
		fmt.Fprintf(&builder, "... %d panic(s) elided ...\n", numPrevious-1)
	}
	if numPrevious >= 1 {
		builder.WriteString(last.StringWithStacktrace(m))
	}
	return builder.String()
}

// scratchOwn reports whether obj is an unreal object the active read-only
// entry created; that entry may write it (rule: temporaries it made itself).
// Nested entries share the stretch number, so the object must also belong
// to the realm whose code runs now (none for view-only library code).
func (m *Machine) scratchOwn(obj Object) bool {
	if obj == nil || m.Alloc.scratch == 0 {
		return false
	}
	oi := obj.GetObjectInfo()
	return oi.scratch == m.Alloc.scratch && !oi.GetIsReal() &&
		oi.ID.PkgID == m.Alloc.allocPkgID()
}

// unstoredWrite reports whether obj is the read-only realm's own object, not
// finalized yet; when recordWrite is true it records obj (and a heap wrapper's
// inner object) so finalize can refuse if the write's target is then stored.
func (m *Machine) unstoredWrite(obj Object, recordWrite bool) bool {
	if obj == nil || m.viewRealm == nil {
		return false
	}
	oi := obj.GetObjectInfo()
	if oi.ID.IsFinalized() || oi.ID.PkgID != m.viewRealm.ID {
		return false
	}
	if !recordWrite {
		return true
	}
	if oi.s3Written {
		return true
	}
	oi.s3Written, m.Alloc.s3Written = true, true
	if hiv, ok := obj.(*HeapItemValue); ok {
		m.unstoredWrite(scratchObject(m.Store, &hiv.Value), true)
	}
	return true
}

// unstoredV3Write reports whether obj is a fresh (unsaved) object belonging
// to the active realm (or transient) that a 0.9 plain-interface call in a 0.10
// realm may mutate under v3StoredOnly, recording the R2.5 taint when
// recordWrite is true so finalize refuses to persist it.
func (m *Machine) unstoredV3Write(obj Object, recordWrite bool) bool {
	if obj == nil || obj.GetIsReal() || m.viewOnly || m.Realm == nil {
		return false
	}
	oi := obj.GetObjectInfo()
	if oi.ID.IsFinalized() {
		return false
	}
	if !oi.ID.IsZero() && oi.ID.PkgID != m.Realm.ID {
		return false
	}
	if owner, ok := m.crossOwners[obj]; ok && owner != m.Realm.ID {
		return false
	}
	if hiv, ok := obj.(*HeapItemValue); ok {
		switch inner := hiv.Value.V.(type) {
		case *StructValue, *ArrayValue:
			if !m.unstoredV3Write(inner.(Object), recordWrite) {
				return false
			}
		}
	}
	if !recordWrite {
		return true
	}
	if !oi.s3Written {
		oi.s3Written, m.Alloc.s3Written = true, true
	}
	return true
}

// markViewWrite marks a heap item read-only code wrote but did not make;
// finalize refuses to store it.
func (m *Machine) markViewWrite(hiv *HeapItemValue) {
	if !m.scratchOwn(hiv) {
		hiv.GetObjectInfo().s3Written, m.Alloc.s3Written = true, true
	}
}

// recordS3Wrapper records the heap wrapper a write through tv passed through.
func (m *Machine) recordS3Wrapper(tv *TypedValue) {
	if pv, ok := tv.V.(PointerValue); ok {
		if hiv, ok := pv.Base.(*HeapItemValue); ok {
			hiv.GetObjectInfo().s3Written, m.Alloc.s3Written = true, true
		}
	}
}

// viewOwns reports whether tv belongs to the realm whose code runs read-only:
// that code may read, and so convert, its own realm's values.
func (m *Machine) viewOwns(tv *TypedValue) bool {
	if m.viewRealm == nil {
		return false
	}
	if rv, ok := tv.V.(RefValue); ok && rv.PkgPath != "" {
		return rv.PkgPath == m.viewRealm.Path
	}
	return !tv.IsReadonlyBy(m.Store, m.GasMeter, m.viewRealm.ID, PkgID{})
}

// scratchObject returns the object a write through tv lands in, if any,
// loading it from store when only its RefValue is in memory.
// For PointerValue, returns cv.GetBase(store) directly without unwrapping a
// *HeapItemValue's inner value: *p writes the HeapItemValue slot itself, not
// its pointee (and unwrapping would confuse a real or pre-stretch HIV with a
// fresh target allocated in the current stretch).
func scratchObject(store Store, tv *TypedValue) Object {
	return baseObjectOfValue(store, tv.V)
}

// scratchSeq numbers read-only stretches across machines (package init and
// main run on different ones). Only equality matters, so any unique value
// is deterministic in effect; 0 means none.
var scratchSeq atomic.Uint32

func nextScratch() uint32 {
	n := scratchSeq.Add(1)
	if n == 0 {
		n = scratchSeq.Add(1)
	}
	return n
}
