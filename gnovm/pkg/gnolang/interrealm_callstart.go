package gnolang

// The mode a call starts in (pr6495_cross_to_write.md): decideCallStart is the
// one place that answers it; pushFrameCall gathers the facts and applies it.

// startKind is the first step of a call start.
type startKind uint8

const (
	startKeep          startKind = iota // run in the caller's mode
	startCross                          // write as the callee's realm, in a new crossing
	startWrite                          // write as callStart.realm
	startView                           // view-only: no realm, every stored object refused
	startReadOnly                       // read-only as callStart.realm (entered without crossing)
	startNotCrossing                    // error: cross-call of a non-crossing function
	startExternalCur                    // error: cur-call into another realm's crossing function
	startAskCalledBy                    // fill callFacts.calledBy, then ask again
	startAskForeignLib                  // fill callFacts.foreign, then ask again
	startAskBorrow                      // fill callFacts.borrowTo, then ask again
)

// callStart is decideCallStart's answer, applied in field order.
type callStart struct {
	kind     startKind
	realm    *Realm // startWrite, startReadOnly
	borrow   bool   // then write as borrowTo (a /p/-owned receiver's package)
	borrowTo *Realm
	byValue  bool // then read-only by value as the realm then current
}

// callFacts are what decideCallStart reads about one call besides the machine.
// calledBy, foreign and borrowTo cost gas or fill a cache: the caller computes
// each only when an answer asks for it, as the call path always has.
type callFacts struct {
	cx          *CallExpr
	fv          *FuncValue
	pv          *PackageValue // the callee's package
	withCross   bool
	realmPkg    bool          // the callee is /r/- or /e/-declared
	last        *PackageValue // the calling package; read only where a rule needs it
	enclosing   string        // calling frame's trusted enclosing caller package (O(1) R2c 2-hop)
	recvSet     bool          // a receiver is bound (method call or method value)
	pOwned      bool          // the receiver is owned by the callee's own /p/ package
	recvPID     PkgID         // the receiver's package, when pOwned
	bindPID     PkgID         // a method value's binder stamp
	bindScratch uint32
	viaIface    bool
	viaValue    bool

	calledBy, haveCalledBy bool
	foreign, haveForeign   bool
	borrowTo               *Realm
	haveBorrow             bool
}

// decideCallStart answers whether a call starts writable, read-only, view-only
// or in the caller's mode. It reads the machine as it is right after the
// callee's frame is pushed and changes nothing; an ask* answer names a costly
// fact to fill before asking again.
func (m *Machine) decideCallStart(f *callFacts) callStart {
	if f.withCross {
		if !f.fv.IsCrossing() {
			return callStart{kind: startNotCrossing}
		}
		return callStart{kind: startCross}
	}
	if f.fv.IsCrossing() {
		// A read-only frame of the callee's realm is still that realm's code:
		// doOpCall's identity check reports a stale cur.
		if m.Realm != f.pv.Realm && !m.readOnlyOf(f.pv.Realm) {
			return callStart{kind: startExternalCur}
		}
		return callStart{kind: startKeep}
	}
	// Not cross nor crossing. A realm's stored state changes only during a
	// crossing call into it:
	//
	//   #1. /r/- or /e/-declared function/method/closure entered from another
	//       realm (or from read-only code) runs read-only: it constructs its
	//       realm's objects and writes only objects allocated in the current
	//       read-only stretch, never stored ones. Its own realm's calls are
	//       unchanged.
	//
	//   #2. Otherwise (/p/-declared) → only a receiver owned by the callee's own
	//       /p/ package borrows, so the post-init immutability gate reports the
	//       write. A receiver owned by another realm is a view, real or not, and
	//       the method's writes hit the readonly gate.
	//
	//       A method value (x.M bound earlier, then called) writes for its
	//       binder only while every frame down to the nearest /r/ or /e/
	//       one runs as the binder; otherwise it runs view-only, so neither
	//       the binder's nor a caller's stored objects can be written
	//       through it. A receiver owned by the callee's own /p/ package borrows
	//       as in a direct call (unless rejected as a foreign library).
	//
	//   A /p/- or stdlib-declared closure borrows nothing. Called by value, it
	//   acts for the realm (read-only) only if R2c trusts its package, the
	//   same however it was made or wrapped; otherwise it runs view-only.
	//
	// Stdlib-stamped receivers are EXCLUDED from borrow rule #2: stdlib is
	// a trusted, frozen transform library that owns no mutable state, so
	// its methods run with the CALLER's authority (m.Realm unchanged), not
	// stdlib's. This lets a stdlib method write a caller-supplied out-param
	// buffer (e.g. base64.Encode(dst, src) where dst is caller-owned), while
	// still blocking writes to a third realm's data (foreign != caller). It
	// also keeps the nil-realm write hole closed: a tx's entry realm is
	// non-nil, so a stdlib method writing a foreign /r/ object is rejected
	// by the readonly gate against the caller's realm.
	if f.realmPkg {
		switch {
		case m.Realm == nil && !m.viewOnly:
			return callStart{kind: startWrite, realm: f.pv.GetRealm()} // no realm context (genesis, tooling)
		case m.Realm != nil && m.Realm.Path == f.pv.PkgPath:
			// the realm's own code; a function value called by value writes
			// only while lent in place to a live call
			return callStart{kind: startKeep, byValue: m.byValueReadOnly(f, m.Realm, m.viewOnly)}
		case m.viewOnly && m.viewRealm != nil && m.viewRealm.Path == f.pv.PkgPath:
			return callStart{kind: startKeep} // the same realm's code inside its read-only entry
		default:
			// Entered without crossing: a realm's stored state changes only
			// during a crossing call into it.
			return callStart{kind: startReadOnly, realm: f.pv.GetRealm()}
		}
	}
	// /p/ or stdlib callee: each rule below sees the mode the ones above left.
	// actor is the realm the code acts for: a read-only stretch acts for its
	// realm on the objects it made, so library code is judged against it too.
	kind, realm, view := startKeep, m.Realm, m.viewOnly
	actor := m.actingRealm()
	// Rule #2 prelude (see "A method value" above).
	if f.bindPID.IsRealmPkg() && !f.pOwned {
		if !f.haveCalledBy {
			return callStart{kind: startAskCalledBy}
		}
		if !f.calledBy {
			kind, realm, view, actor = startView, nil, true, nil
		}
	}
	// A /p/ method reached through an interface or a method value runs code the
	// caller picked; it acts for the realm only if foreignLib trusts its
	// package. A method value bound under another realm, or while view-only
	// (zero stamp outside the active read-only stretch, or viewOnlyPkgID),
	// acts for no realm at all, whatever its receiver.
	if f.viaValue && madeElsewhere(f.bindPID, f.bindScratch, realm, actor, m.Alloc.scratch) && f.fv.PkgPath != uversePkgPath {
		kind, realm, view, actor = startView, nil, true, nil
	}
	// A library closure or handle reached through a value is judged by its
	// code's package alone, however it was made or wrapped: trusted only if
	// imported directly. A value named by the call, or lent live, is not.
	// An untrusted library's package-owned receiver (pOwned) is checked the
	// same way so `evil.Default` cannot bypass R2.4/R2.5.
	closure := !f.recvSet && f.cx.GetAttribute(ATTR_NAMED_CALLEE) != true &&
		!m.lendLiveAs(f.fv, realm, view)
	if (f.viaIface || f.viaValue || closure) && actor != nil &&
		f.fv.PkgPath != actor.Path && f.fv.PkgPath != f.last.PkgPath {
		if !f.haveForeign {
			return callStart{kind: startAskForeignLib}
		}
		if f.foreign {
			kind, realm, view = startView, nil, true
		}
	}
	// A borrow from read-only code is read-only too: the method may write the
	// library's unsaved objects, and finalize refuses to store one it wrote.
	// With no realm to borrow, read-only code stays as it is.
	// Untrusted foreign libraries stay pure view-only when actor != nil; a
	// method value bound elsewhere (actor == nil) still borrows read-only.
	if f.pOwned && !f.foreign && (realm == nil || f.recvPID != realm.ID) {
		if !f.haveBorrow {
			return callStart{kind: startAskBorrow}
		}
		if !view || f.borrowTo != nil {
			return callStart{kind: kind, borrow: true, borrowTo: f.borrowTo,
				byValue: view || m.byValueReadOnly(f, f.borrowTo, false)}
		}
	}
	return callStart{kind: kind, byValue: m.byValueReadOnly(f, realm, view)}
}

// byValueReadOnly reports whether a call that would run as realm (viewOnly as
// given) runs read-only instead: a non-crossing callee reached by value whose
// loan is not live, unless the test runner itself made the call.
func (m *Machine) byValueReadOnly(f *callFacts, realm *Realm, viewOnly bool) bool {
	return !f.withCross && !f.fv.IsCrossing() && realm != nil && calledByValue(f.cx) &&
		!m.lendLiveAs(f.fv, realm, viewOnly) && !m.testRunnerCall()
}

// askCallStart asks decideCallStart until it answers, filling each costly
// fact it asks for once, in the order it asks.
func (m *Machine) askCallStart(f *callFacts) callStart {
	for {
		cs := m.decideCallStart(f)
		switch cs.kind {
		case startAskCalledBy:
			f.calledBy, f.haveCalledBy = m.calledBy(f.bindPID), true
		case startAskForeignLib:
			f.foreign, f.haveForeign = m.foreignLibWithEnclosing(f.fv, f.last.PkgPath, f.enclosing, f.viaIface || f.viaValue || !f.recvSet), true
		case startAskBorrow:
			objpv := m.Store.GetObject(ObjectIDFromPkgID(f.recvPID)).(*PackageValue)
			f.borrowTo, f.haveBorrow = objpv.GetRealm(), true
			assertBorrowedRealm(objpv.PkgPath, f.borrowTo)
		default:
			if callStartHook != nil { // a copy, so f stays on the stack
				g := *f
				callStartHook(m, &g, cs)
			}
			return cs
		}
	}
}

// callStartHook, when set by a test, sees each call start as answered.
var callStartHook func(m *Machine, f *callFacts, cs callStart)

// madeElsewhere reports whether a method value bound under maker acts for none
// here. A stripped or pure-startView method value (viewOnlyPkgID) always acts
// for none. A zero stamp is allowed only for a method value bound right inside
// the active read-only stretch (realm == nil && actor != nil && bmvScratch != 0
// && bmvScratch == allocScratch); otherwise it acts for none when an actor is
// present. A realm stamp acts only for that realm.
func madeElsewhere(maker PkgID, bmvScratch uint32, realm, actor *Realm, allocScratch uint32) bool {
	if maker.IsViewOnlyPkg() {
		return true
	}
	if maker.IsZero() {
		if realm == nil && actor != nil && bmvScratch != 0 && bmvScratch == allocScratch {
			return false
		}
		return actor != nil
	}
	return actor != nil && maker != actor.ID
}
