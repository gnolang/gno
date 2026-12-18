package gnolang

import (
	"fmt"
	"reflect"
	"strings"
)

func (m *Machine) doOpPrecall() {
	cx := m.PopExpr().(*CallExpr)
	// Convert now, while m.Realm is still the caller's: the call may change it.
	m.convertResultsPassedAsArgs(cx)
	v := m.PeekValue(1 + cx.NumArgs).V
	if v == nil {
		m.Panic(typedRuntimeError("runtime error: call of nil function"))
	}

	switch fv := v.(type) {
	case *FuncValue:
		m.incrCPU(OpCPUPrecallFunc)
		m.pushFrameCall(cx, fv, TypedValue{}, PkgID{}, 0, false, false, "", false)
		m.PushOp(OpCall)
		isCrossing := fv.IsCrossing()
		if isCrossing {
			m.PushOp(OpEnterCrossing)
		}
		if cx.IsWithCross() {
			m.installCrossingCur(cx, isCrossing, fv.PkgPath)
		}
	case *BoundMethodValue:
		m.incrCPU(OpCPUPrecallBoundMethod)
		fn, recv, plainEmbed := fv.Func, fv.Receiver, false
		// A lazy interface bind resolves its concrete method + receiver at
		// call time, walking the saved operand's current value (Go's call-time
		// dispatch). A resolved bind is used as-is. nil derefs raise within the
		// walk (caught by the Run loop).
		if fv.IsLazy() {
			fn, recv, plainEmbed = resolveLazyBound(m, fv)
		}
		// The receiver of a lazy bind or of a direct x.M(...) call is copied
		// now, under the callee's realm (see getPointerToForCall). A stored
		// bound value's receiver is copied there too (see copyBoundReceiver).
		uncopied := fv.IsLazy() || isDirectValMethodCall(cx)
		bindPID, bindScratch := methodValueBinder(cx, fv)
		m.pushFrameCall(cx, fn, recv, bindPID, bindScratch, false, uncopied, fv.plainIfaceBindPkg(), plainEmbed)
		if fr := m.LastFrame(); uncopied {
			fr.Receiver = copyCallRecv(m.Alloc, m.Store, fr.Receiver)
		} else {
			fr.Receiver = m.copyBoundReceiver(fv, fr.Receiver)
		}
		m.PushOp(OpCall)
		isCrossing := fn.IsCrossing()
		if isCrossing {
			m.PushOp(OpEnterCrossing)
		}
		if cx.IsWithCross() {
			m.installCrossingCur(cx, isCrossing, fn.PkgPath)
		}
	case TypeValue:
		m.incrCPU(OpCPUPrecallTypeConv)
		// Do not pop type yet.
		// No need for frames.
		xv := m.PeekValue(1)
		// When the preprocessor wraps a shift RHS in uint(),
		// it sets ATTR_SHIFT_RHS so we can reject negative
		// values before the conversion.
		if cx.GetAttribute(ATTR_SHIFT_RHS) == true {
			if xv.Sign() < 0 {
				m.Panic(typedRuntimeError(fmt.Sprintf("runtime error: negative shift amount: %v", xv)))
			}
		}
		m.PushOp(OpConvert)
		if debug {
			if len(cx.Args) != 1 {
				panic("conversion expressions only take 1 argument")
			}
		}
	default:
		// e.g. when *CallExpr.NumArgs is wrong.
		panic(fmt.Sprintf(
			"unexpected function value type %s %v",
			reflect.TypeOf(v).String(), v,
		))
	}
}

// installCrossingCur replaces the cross-arg slot with a freshly minted
// cur realm and records it on the just-pushed frame.
//
// Two paths, distinguished by what Args[0] evaluated to on the value
// stack:
//
//   - Compiler-synthesized `.origin` (MsgCall chain root):
//     preprocessor replaced Args[0] with a constNil, so its stack
//     slot is undefined. The new cur's prev comes from
//     m.callingCurOrOrigin() — a frame walk that finds the topmost
//     crossing frame's Cur (or the per-tx origin).
//
//   - Explicit `cross(rlm)`: Args[0] is the inner cross CallExpr. At
//     runtime cross's native body validates IsCurrent-strict on rlm
//     and pushes it back unchanged, so the stack slot holds the
//     validated realm value. We use it directly as the new cur's
//     prev — no second IsCurrent check needed here.
func (m *Machine) installCrossingCur(cx *CallExpr, isCrossing bool, pkgPath string) {
	if !isCrossing {
		panic("non-crossing function in cross call")
	}
	argtv := m.PeekValue(cx.NumArgs)
	var prev TypedValue
	if argtv.IsUndefined() {
		// .origin path.
		prev = m.callingCurOrOrigin()
	} else {
		// cross(rlm) form: argtv is the realm value cross pushed
		// back after its own IsCurrent-strict check.
		prev = *argtv
	}
	crlm := NewConcreteRealm(m.Alloc, pkgPath, prev)
	argtv.Assign(m.Alloc, m.Store, crlm, false)
	m.LastFrame().Cur = crlm
}

// curUsesPreprocessOrigin reports whether tv is a captured realm whose
// prev field is the preprocess-time placeholder origin. The placeholder
// is baked into the `.cur` ConstExpr by preprocess.go for main(cur realm)
// / init(cur realm); at runtime we detect it so the doOpCall fix can swap
// in the per-tx origin carrying the real OriginCaller addr.
//
// The detection is BY IDENTITY against the one package-level placeholder
// (gOriginRealmTV), not by shape: `.cur` is only ever baked by an
// in-process preprocess of a synthesized call statement (runFunc,
// MaybeInjectCurForEval), so the value carries the global's own pointer,
// while a materialized per-tx origin — including one whose OriginCaller
// is empty, as in every query and the test harness — is a fresh
// allocation that never matches.
func (m *Machine) curUsesPreprocessOrigin(tv *TypedValue) bool {
	sv := derefRealmStruct(tv)
	if sv == nil || len(sv.Fields) < 3 {
		return false
	}
	prev, ok := sv.Fields[2].V.(PointerValue)
	if !ok {
		return false
	}
	hiv, _ := prev.Base.(*HeapItemValue)
	// BY IDENTITY AGAINST THE ONE PLACEHOLDER, not by what it looks like.
	//
	// This used to ask "is prev origin-shaped AND is its address empty?" — a
	// description, not an identity. buildOriginRealm mints a FRESH origin realm
	// whose address is whatever OriginCaller holds, and OriginCaller is
	// deliberately empty wherever there is no signer: every query
	// (withQueryEvalMachine) and the test harness. So the materialized value
	// answered the description too, matched again at the next hop, and the
	// rebuild cascaded down the whole call chain — handing each callee a fresh
	// identity of its own instead of its caller's, and skipping the check below
	// at every level, since a rebuilt cur is exempt from it. It failed open:
	// the minted identity's Previous() reads as a direct user call, which is a
	// wider answer than the caller's own.
	//
	// The preprocessor's placeholder is a single package-level value created
	// once (gOriginRealmTV), so pointer identity answers exactly the question
	// meant all along — "is this THE placeholder?" — and a materialized realm,
	// being freshly allocated, can never be mistaken for it however empty its
	// address is.
	return hiv != nil && hiv == originPlaceholderHIV()
}

// originPlaceholderHIV returns the single HeapItemValue that the preprocessor's
// `.cur` placeholder points at as its prev.
func originPlaceholderHIV() *HeapItemValue {
	pv, ok := gOriginRealmTV.V.(PointerValue)
	if !ok {
		return nil
	}
	hiv, _ := pv.Base.(*HeapItemValue)
	return hiv
}

// callingCurOrOrigin returns the captured cur TypedValue of the most recent
// crossing call frame on the stack, or the per-tx origin realm when none
// exists. The origin realm mirrors runtime.PreviousRealm() at the chain
// root (addr=OriginCaller, pkgPath="").
//
// Skips:
//   - non-call frames (loops, blocks).
//   - non-crossing call frames (no WithCross or DidCrossing).
//   - frames whose Cur has not been set yet (the just-pushed frame at the
//     top during doOpPrecall — its Cur is assigned right after we return).
//
// The walk is intentionally simpler than execctx.GetRealm: we only need
// the immediate captured prev, not a height-based ancestor selection.
func (m *Machine) callingCurOrOrigin() TypedValue {
	if cur, ok := m.topCrossingCur(); ok {
		return cur
	}
	return buildOriginRealm(m)
}

// topCrossingCur returns the topmost crossing frame's captured Cur, if
// any. This is the single frame walk anchoring "the live cur": it backs
// callingCurOrOrigin (origin fallback), topmostCrossingFrameCurHIV
// (IsCurrent/cross/Sub guards), and PresentedRealmAt (the unsafe.*
// identity chain).
//
// Skips:
//   - non-call frames (loops, blocks).
//   - non-crossing call frames (no WithCross or DidCrossing).
//   - frames whose Cur has not been set yet (the just-pushed frame at
//     the top during doOpPrecall, or native crossing functions).
//
// Crossing functions entered without cross inherit their caller's Cur
// (pointer-identical), so the first crossing frame with a captured Cur
// anchors the chain.
func (m *Machine) topCrossingCur() (TypedValue, bool) {
	for i := len(m.Frames) - 1; i >= 0; i-- {
		fr := &m.Frames[i]
		if !fr.IsCall() {
			continue
		}
		if !(fr.WithCross || fr.DidCrossing) {
			continue
		}
		if fr.Cur.T == nil {
			continue
		}
		return fr.Cur, true
	}
	return TypedValue{}, false
}

var gReturnStmt = &ReturnStmt{}

// crossingFromTestFile reports whether fv is a crossing function declared
// in a *_test.gno file. Used by doOpEnterCrossing to allow `p/` test files
// to declare and call crossing functions (production p/ code still can't —
// see crossingAllowed in preprocess.go).
//
// fv.FileName is populated for top-level FuncDecls but empty for function
// literals (closures). For literals we walk to the Source AST node and
// read its Location.File.
func crossingFromTestFile(fv *FuncValue) bool {
	if strings.HasSuffix(fv.FileName, "_test.gno") {
		return true
	}
	if fv.Source == nil {
		return false
	}
	return strings.HasSuffix(fv.Source.GetLocation().File, "_test.gno")
}

// This used to be the crossing() uverse function.
// It should be run once upon calling every crossing function,
// whether or not it was cross-called.
func (m *Machine) doOpEnterCrossing() {
	// Sanity check.
	fr1 := m.PeekCallFrame(1) // fr1.LastPackage called to create fr1.
	if !m.Package.IsRealm() {
		// Allow crossing functions declared in *_test.gno files so p/
		// package tests can declare `TestXxx(cur realm, t *testing.T)`
		// and drive migrated methods. Also allow the top-level `main`
		// in ephemeral /e/ run packages so MsgRun scripts can opt into
		// `func main(cur realm)`. Preprocess already enforces both
		// carve-outs; this runtime check is the matching gate.
		if !IsEphemeralPath(m.Package.PkgPath) &&
			(fr1 == nil || fr1.Func == nil || !crossingFromTestFile(fr1.Func)) {
			panic("expected crossing function in a realm package")
		}
	}

	// Verify prior fr.WithCross or fr.DidCrossing.
	// NOTE: fr.WithCross may or may not be true,
	// crossing() (which sets fr.DidCrossing) can be
	// stacked.
	//
	// Walk m.Frames once from top to bottom, counting only call frames,
	// so each frame is visited at most once: O(D) in call depth. The
	// charge is OpCPUSlopeEnterCrossing per call frame visited, applied
	// at the accept exit. i counts one extra virtual step for the faux
	// deployer frame, which is what the walk actually costs to discover.
	var i int64
	for cursor := len(m.Frames) - 1; ; cursor-- {
		var fri *Frame
		if cursor >= 0 {
			fri = &m.Frames[cursor]
			if !fri.IsCall() {
				continue
			}
		}
		i++
		if 1 < i && fri == nil {
			// For stage add, meaning init() AND
			// global var decls inherit a faux
			// frame of index -1 which crossed from
			// the package deployer.
			// For stage run, main() does the same,
			// so main() can be crossing or not, it
			// doesn't matter. This applies for
			// MsgRun() as well as tests. MsgCall()
			// runs like cross(fn)(...) which
			// meains fri.WithCross would have been
			// found below.
			m.incrCPU(i * OpCPUSlopeEnterCrossing)
			fr1.SetDidCrossing()
			return
		}
		if fri.WithCross || fri.DidCrossing {
			// NOTE: fri.DidCrossing implies
			// everything under it is also valid.
			// fri.DidCrossing && !fri.WithCross
			// can happen with an implicit switch.
			m.incrCPU(i * OpCPUSlopeEnterCrossing)
			fr1.SetDidCrossing()
			return
		}
		// Neither fri.WithCross nor fri.DidCrossing, yet
		// Realm already switched implicitly.
		// A by-value call's read-only entry is the one legitimate implicit switch: it
		// clears m.Realm but keeps this frame in its realm's code.
		if fri.LastRealm != m.Realm && !m.readOnlyOf(fri.LastRealm) {
			panic("crossing could not find corresponding cross(fn)(...) call")
		}
	}
	// NOTE: this loop must never exit without setting fr1.DidCrossing or panicking.
}

// copyBoundReceiver copies the receiver of a stored bound-method value. One
// bound before nested children were loaded on copy holds its receiver's unread
// children as refs it shares with the original, so a value method would write
// through them into the stored original; copying here (the receiver may still
// be a ref, which Copy loads and duplicates) keeps the write on the copy. A
// bound-method value bound after that change is in memory (unreal) and already
// holds a private receiver copy, so this does not fire for it. For a pointer
// receiver recv holds a pointer, which Copy duplicates shallowly, leaving the
// pointed-to value shared as Go does.
func (m *Machine) copyBoundReceiver(bmv *BoundMethodValue, recv TypedValue) TypedValue {
	if bmv.GetIsReal() {
		return recv.Copy(m.Alloc, m.Store)
	}
	return recv
}

func (m *Machine) doOpCall() {
	// NOTE: Frame won't be popped until the statement is complete, to
	// discard the correct number of results for func calls in ExprStmts.
	fr := m.LastFrame()
	fv := fr.Func
	fs := fv.GetSource(m.Store)
	ft := fr.Func.GetType(m.Store)
	// Charge parameters and captures before acquiring the block, so an
	// out-of-gas stops before that work. Matches doOpReturnCallDefers.
	m.incrCPU(OpCPUSlopeCallParam*int64(len(ft.Params)) +
		OpCPUSlopeCallCapture*int64(len(fv.Captures)))
	// Create new block scope.
	pb := fr.Func.GetParent(m.Store)
	b := m.acquireBlock(fs, pb)

	// Copy *FuncValue.Captures into block
	// NOTE: addHeapCapture in preprocess ensures order.
	if len(fv.Captures) != 0 {
		if len(fv.Captures) > len(b.Values) {
			panic("should not happen, length of captured variables must not exceed the number of values")
		}
		for i := range fv.Captures {
			b.Values[len(b.Values)-len(fv.Captures)+i] = fv.Captures[i].Copy(m.Alloc, m.Store)
		}
	}

	m.PushBlock(b)
	m.resolveNativeBody(fv)
	if fv.nativeBody == nil {
		fbody := fv.GetBodyFromSource(m.Store)
		if len(ft.Results) == 0 {
			// Push final empty *ReturnStmt;
			// TODO: transform in preprocessor instead.
			// NOTE: m.PushOp(OpReturn) doesn't handle defers.
			m.PushStmt(gReturnStmt)
			m.PushOp(OpExec)
		} else {
			// NOTE: not a bound method.
			numParams := len(ft.Params)
			// Initialize return variables with default value.
			for i, rt := range ft.Results {
				dtv := checkedDefaultTypedValue(m.Alloc, rt.Type)
				ptr := b.GetPointerToInt(nil, numParams+i)
				// Write to existing heap item if result is heap defined.
				ptr.TV.AssignToBlock(dtv)
			}
		}
		// Exec body.
		b.bodyStmt = bodyStmt{
			Body:          fbody,
			BodyLen:       len(fbody),
			NextBodyIndex: -2,
		}
		m.PushOp(OpBody)
		m.PushStmt(b.GetBodyStmt())
	} else {
		// No return exprs and no defers, safe to skip OpEval.
		// NOTE: m.PushOp(OpReturn) doesn't handle defers.
		m.PushOp(OpReturn)
		// Call native function.
		// It reads the native function from the frame,
		// so this op follows (this) OpCall.
		m.PushOp(OpCallNativeBody)
	}
	// Construct arg values.
	bft := ft
	if !fr.Receiver.IsUndefined() {
		bft = ft.BoundType()
	}
	var args []TypedValue
	if fv.PkgPath == uversePkgPath && (fv.Name == "len" || fv.Name == "cap") {
		// len and cap read the length alone, and a copy of a stored array
		// would load every element for nothing.
		args = []TypedValue{*m.PopValue()}
	} else {
		args = m.popCopyArgs(bft, fr.NumArgs, fr.IsVarg, fr.Receiver, fr.callerHold())
		m.handOffLends(fr, args)
		m.lendArgs(fr, fs, args)
	}
	// Interrealm v3 Crossing Stamp rule: any fresh (unreal) object leaving
	// RW(A) (or /e/) via crossing call arguments is stamped owner = A.
	if fr.WithCross && fr.LastRealm != nil && !fr.LastRealm.ID.IsImmutablePkg() {
		m.stampCrossingValues(fr.LastRealm.ID, args...)
	}
	// Assign parameters in forward order.
	for i, argtv := range args {
		b.Values[i].AssignToBlock(argtv)
	}
	// Inherit fr.Cur from the block for crossing functions entered without
	// a cross-call (doOpPrecall sets fr.Cur only for cross-call entries).
	// Bound-method receivers occupy block[0], so cur is at block[1] for
	// methods and block[0] otherwise. If the inherited cur's prev is the
	// preprocess-time placeholder (built without OriginCaller knowledge),
	// rebuild with the per-tx origin so cur.Previous() carries the EOA
	// addr that runtime.PreviousRealm() surfaces.
	//
	// Skip natives: uverse helpers like cross(rlm realm) realm satisfy
	// ft.IsCrossing() at runtime because their generic X param resolves
	// to realm, but they were never registered with a preprocess-time
	// origin placeholder. Inheriting + rebuilding here would replace
	// the caller-supplied rlm with a fresh uverse-pkgPath realm and
	// trip cross's IsCurrent-strict check.
	m.installInheritedCur(fr, fv, b)
}

func (m *Machine) resolveNativeBody(fv *FuncValue) {
	if fv.nativeBody != nil || fv.NativePkg == "" {
		return
	}
	fv.nativeBody = m.Store.GetNative(fv.NativePkg, fv.NativeName)
	if fv.nativeBody == nil {
		panic(fmt.Sprintf("natively defined function (%q).%s could not be resolved", fv.NativePkg, fv.NativeName))
	}
}

// installInheritedCur gives a crossing function entered WITHOUT cross() the
// identity its caller was running as, and refuses a value that is not the
// caller's own.
//
// SHARED BY doOpCall AND doOpReturnCallDefers, and it has to be. The defer path
// duplicates doOpCall's block setup — its own comment says so — and the copy
// left this out, so `defer target(cur)` ran a crossing function with no identity
// installed and no check performed, while the identical undeferred call was
// refused. One function means the two paths cannot drift apart again.
func (m *Machine) installInheritedCur(fr *Frame, fv *FuncValue, b *Block) {
	// WHERE `cur` SITS IN THE BLOCK. A method's receiver occupies b.Values[0]
	// either way, so `cur` is at 1 for every method and 0 otherwise.
	//
	// fv.IsMethod, NOT fr.Receiver. A METHOD EXPRESSION — `f := (*S).m; f(s,
	// cur)` — passes the receiver as an ordinary first argument, so fr.Receiver
	// is undefined while the block still starts with the receiver. Keying off
	// fr.Receiver left curIdx at 0 there and read the RECEIVER as if it were
	// the cur: a legitimate call passing its genuine cur was rejected, because
	// a *S is not a realm and so matched no caller identity. That was invisible
	// while ft.IsCrossing() answered false for methods and the whole block was
	// skipped; making the block run for methods turned a silent no-op into a
	// hard panic on valid code. IsMethod is a property of the declaration and
	// is true for both spellings.
	curIdx := 0
	if fv.IsMethod || !fr.Receiver.IsUndefined() {
		curIdx = 1
	}
	// fv.IsCrossing(), NOT ft.IsCrossing(), AND THE DIFFERENCE IS A METHOD.
	// `ft` is the UNBOUND type: for `func (s *S) M(cur realm)` its Params[0] is
	// the receiver, so ft.IsCrossing() — which only ever looks at Params[0] —
	// answered false for every crossing method, and this whole block was
	// skipped. No frame identity was installed and the check below never ran;
	// the `curIdx = 1` adjustment just above could not be reached at all.
	// fv.Crossing is set at preprocess from the DECLARED type, which excludes
	// the receiver, so it is already right for methods — and it is the same
	// predicate doOpPrecall uses a few lines up for the same question.
	if fv.IsCrossing() && fv.nativeBody == nil && fr.Cur.T == nil && len(b.Values) > curIdx {
		// Capture the caller's live crossing cur BEFORE this frame's Cur is
		// set: topCrossingCur skips frames whose Cur is still unset, so right
		// now it resolves to the caller's, not ours. Used by the check below.
		callerCur, hasCallerCur := m.topCrossingCur()

		// Unwrap a heap-promoted slot: when cur is captured by a nested
		// closure, the preprocessor heap-promotes its block slot, so
		// b.Values[curIdx] is a *HeapItemValue wrapper rather than the
		// realm PointerValue itself. Storing the wrapper on fr.Cur would
		// hide the underlying HIV from realmHIV (used by .grealm.IsCurrent
		// and cross's strict check), making the frame invisible to the
		// HIV-identity walk. Deref to keep fr.Cur shaped like a normal
		// PointerValue+HIV realm. The block slot itself must stay heap-
		// wrapped (the closure-capture preprocess check at doOpFuncLit
		// expects ptr.TV.T to be heapItemType), so the preprocess-origin
		// rebuild writes into the HIV's Value field rather than replacing
		// the slot entry.
		bvSlot := &b.Values[curIdx]
		hiv, isHeap := bvSlot.V.(*HeapItemValue)
		if isHeap {
			fr.Cur = hiv.Value
		} else {
			fr.Cur = *bvSlot
		}
		rebuilt := false
		if m.curUsesPreprocessOrigin(&fr.Cur) {
			fresh := NewConcreteRealm(m.Alloc, fv.PkgPath, buildOriginRealm(m))
			fr.Cur = fresh
			rebuilt = true
			if isHeap {
				hiv.Value = fresh
			} else {
				*bvSlot = fresh
			}
		}
		// The inherited cur must be the CALLER'S OWN. A crossing function
		// entered without cross() takes its frame Cur verbatim from the
		// caller-supplied `cur` argument, so when there is a live crossing
		// caller that argument has to be that caller's own current cur — the
		// only realm value a crossing function can pass on by the name `cur`
		// (preprocess rejects any other first arg to a no-cross crossing
		// call). Passing `cur` on from the frame that owns it preserves HIV
		// identity; a `cur` that was rebound, or captured in one crossing
		// frame and forwarded from another, does not. A mismatch means this
		// frame would run as a realm its caller is not in, and
		// IsCurrent()/cross(rlm) would then agree with that.
		//
		// DO NOT DELETE THIS AS DEAD CODE. An earlier revision of this change
		// called it "unreachable from source once the preprocess rejection is
		// in place", and that was false within the same commit:
		// `p := &cur; *p = cur.Previous()` matched no LHS rule, compiled
		// cleanly, and was caught HERE and nowhere else. The RefExpr rejection
		// closes that particular route, but the lesson is that "unreachable
		// from source" is a claim about having enumerated every syntactic
		// route, and it was wrong the first time it was made. This check does
		// not depend on that enumeration being complete, which is the only
		// reason it is worth keeping.
		//
		// Skipped only when the cur was rebuilt from the preprocess-origin
		// placeholder above (main/init/QueryEval) or when the caller is the
		// testing stdlib dispatching a sub-test (see harnessSeedsCur). When
		// neither applies, a non-cross entry into a crossing function MUST
		// have a live crossing caller whose own cur matches fr.Cur — allowing
		// !hasCallerCur would let a non-crossing function (e.g. a second
		// init()) launder any stashed foreign realm value into fr.Cur.
		if !rebuilt && !m.harnessSeedsCur() && (!hasCallerCur || !realmMatchesCurHIV(&fr.Cur, realmHIV(&callerCur))) {
			// WORDED FOR THE PERSON MOST LIKELY TO SEE IT. The reachable
			// source shape is a closure that captured `cur` in one crossing
			// frame and is called from another, which is an ordinary mistake,
			// so the message names that shape and the remedy rather than the
			// invariant. This mirrors the cross() path's wording, which already
			// says "stale capture or sibling frame" for the same underlying
			// condition.
			panic(fmt.Sprintf(
				"crossing function %s was entered without cross(), so it takes its caller's identity — but the value passed is not the caller's own cur (a stale capture from another frame, a sibling frame, or a rebound cur). Pass the caller's own `cur` unchanged, or use cross(cur) to enter as this realm",
				funcDisplayName(fv)))
		}
	}
}

// realmMatchesCurHIV reports whether the realm value tv is the same live cur
// as the one identified by target, by exact HIV identity. Sub-tokens minted
// via cur.Sub(...) are rejected: a sub-token cannot be inherited as a frame's
// cur without crossing (it would install a realm with IsCurrent() == false
// or non-empty subpath as fr.Cur).
func realmMatchesCurHIV(tv *TypedValue, target *HeapItemValue) bool {
	if target == nil {
		return false
	}
	if sv := derefRealmStruct(tv); realmSubpathOf(sv) != "" {
		return false
	}
	recvHIV := realmHIV(tv)
	if recvHIV == nil {
		return false
	}
	return target == recvHIV
}

// harnessSeedsCur reports whether the frame that called the function being
// installed into belongs to the testing stdlib. t.Run hands a crossing
// sub-test closure the TOP-LEVEL test's cur on purpose
// (gnovm/tests/stdlibs/testing/testing.gno), while the live crossing frame is
// whichever helper the test called into before calling t.Run; that is a
// deliberate seeding by trusted test infrastructure, not the stale capture
// the identity check exists to catch. The testing package cannot be reached
// from on-chain code, so this exemption is test-only.
func (m *Machine) harnessSeedsCur() bool {
	caller := m.PeekCallFrame(2) // 1 is the callee frame being installed
	return caller != nil && caller.Func != nil && caller.Func.PkgPath == TestingBasePkgPath
}

// funcDisplayName renders a callee for the diagnostics users see. A function
// literal has no Name, so fall back to its source location: that is exactly
// the callback shape the identity panic is worded for, and an empty name
// makes the panic unactionable.
func funcDisplayName(fv *FuncValue) string {
	if fv.Name != "" {
		return fv.PkgPath + "." + string(fv.Name)
	}
	if fv.Source != nil {
		loc := fv.Source.GetLocation()
		return fmt.Sprintf("%s func literal at %s:%d", fv.PkgPath, loc.File, loc.Line)
	}
	return fv.PkgPath + ".<func literal>"
}

func (m *Machine) doOpCallNativeBody() {
	fv := m.LastFrame().Func
	gi := m.chargeNativeGas(fv)
	fv.nativeBody(m)
	if gi != nil {
		m.chargeNativeGasPost(gi)
	}
}

func (m *Machine) doOpCallDeferNativeBody() {
	fv := m.PopValue().V.(*FuncValue)
	gi := m.chargeNativeGas(fv)
	fv.nativeBody(m)
	if gi != nil {
		m.chargeNativeGasPost(gi)
	}
}

// Used by return and panic operation handlers.
// Must finalize for returns, and must abort for panics.
func (m *Machine) isRealmBoundary(cfr *Frame) bool {
	// Explicit cross-call always marks a realm boundary, regardless of
	// whether m.Realm is tracked. /p/ test code that wraps calls in
	// `func(cur){...}(cross(cur))` relies on this so panics propagating
	// back through the cross frame route to revive(), not all the way up.
	// Pulled out of the `crlm != nil` guard so it fires on m.Realm==nil too
	// (e.g. a stdlib-stamped receiver, which keeps the caller's realm and so
	// may be nil at the top frame of a non-realm test).
	if cfr.WithCross {
		return true
	}
	crlm := m.Realm
	if crlm != nil {
		prlm := cfr.LastRealm
		if crlm != prlm {
			// .WithCross was already handled;
			// This is for implicitly crossed
			// borrow-realms, the storage realm
			// of a method's receiver.
			return true
		} else if m.NumFrames() == 1 {
			// We are exiting the machine's realm.
			if m.Stage == StageAdd {
				// Unless StageAdd, where functions are called
				// during var decls. e.g.
				// // in _test.gno
				// var (
				//   x = struct{}{}
				//   alice = testutils.TestAddress("alice")
				// )
				// Since the package is real (created before
				// RunFiles() w/ _test.gno files), x = 1 will
				// pv.DidUpdate and mark pv.Block as dirty, and
				// when returning from frame 1 TestAddress
				// there will be an unexpected unreal object in
				// pv.Block. RunFiles() will finalize manually
				// after.
				return false
			}
			return true
		}
	}
	return false
}

// isPanicBoundary: recover stops at a call that gained write power over another
// realm (cross, or a realm switch), not at a read-only stretch; a switch into an
// immutable package (/p/, stdlib, main) has none at StageRun, which refuses its writes.
func (m *Machine) isPanicBoundary(cfr *Frame) bool {
	if !m.isRealmBoundary(cfr) {
		return false
	}
	// isRealmBoundary holds without cross only when m.Realm != nil.
	return cfr.WithCross || m.Realm == cfr.LastRealm ||
		!(m.Realm.ID.IsImmutablePkg() && m.Stage == StageRun)
}

// Finalize realm updates if realm boundary.
// NOTE: resource intensive
func (m *Machine) maybeFinalize(cfr *Frame) {
	if m.isRealmBoundary(cfr) && m.Realm != nil && !m.Realm.ID.IsImmutablePkg() {
		// /p/ and stdlib packages now carry a frozen, immutable realm
		// (so the readonly gate works inside their method bodies), but
		// that realm must never be persisted: skip finalization for it.
		// isRealmBoundary still reports the frame as a boundary; we just
		// don't run FinalizeRealmTransaction. Panics use isPanicBoundary.
		m.Realm.FinalizeRealmTransaction(m.Store, m.Alloc.s3Written)
	}
}

// Assumes that result values are pushed onto the Values stack.
func (m *Machine) doOpReturn() {
	// Unwind stack.
	cfr := m.PopUntilLastCallFrame()
	// Interrealm v3 Crossing Stamp rule: stamp fresh objects leaving via crossing return.
	m.stampCrossingReturn(cfr)
	// Finalize if exiting realm boundary.
	m.maybeFinalize(cfr)
	// Reset to before frame.
	m.PopFrameAndReturn()
}

// Like doOpReturn but first copies results to block.
func (m *Machine) doOpReturnAfterCopy() {
	// If there are named results that are heap defined,
	// need to write to those from stack before returning.
	cfr := m.MustPeekCallFrame(1)
	fv := cfr.Func
	ft := fv.GetType(m.Store)
	numParams := len(ft.Params)
	numResults := len(ft.Results)
	fblock := m.Blocks[cfr.NumBlocks] // frame +1
	results := m.PeekValues(numResults)
	for i := range numResults {
		// The caller reads the results off the value stack, so only a named
		// result a closure captured outlives the frame and needs writing back.
		// Copying every result would load the unread children of a stored
		// aggregate into a slot nobody reads.
		hiv, ok := fblock.Values[numParams+i].V.(*HeapItemValue)
		if !ok {
			continue
		}
		// `return r` of the named result r keeps r itself, so a pointer into r
		// still sees what runs after the return.
		rtv := results[i]
		if hiv.Value.V != rtv.V {
			rtv = rtv.Copy(m.Alloc, m.Store)
		}
		fblock.Values[numParams+i].AssignToBlock(rtv)
	}

	// Unwind stack.
	cfr = m.PopUntilLastCallFrame()
	// Interrealm v3 Crossing Stamp rule: stamp fresh objects leaving via crossing return.
	m.stampCrossingReturn(cfr)
	// Finalize if exiting realm boundary.
	m.maybeFinalize(cfr)
	// Reset to before frame.
	m.PopFrameAndReturn()
}

// Like doOpReturn, but with results from the block;
// i.e. named result vars declared in func signatures,
// because return was called with no return arguments.
func (m *Machine) doOpReturnFromBlock() {
	// Copy results from block.
	cfr := m.PopUntilLastCallFrame()
	fv := cfr.Func
	ft := fv.GetType(m.Store)
	numParams := len(ft.Params)
	numResults := len(ft.Results)
	fblock := m.Blocks[cfr.NumBlocks] // frame +1
	for i := range numResults {
		rtv := *fillValueTV(m.Store, &fblock.Values[i+numParams])
		m.PushValueFromBlock(rtv)
	}

	// Interrealm v3 Crossing Stamp rule: stamp fresh objects leaving via crossing return.
	m.stampCrossingReturn(cfr)
	// Finalize if exiting realm boundary.
	m.maybeFinalize(cfr)
	// Reset to before frame.
	m.PopFrameAndReturn()
}

// Before defers during return, move results to block so that
// deferred statements can refer to results with name
// expressions.
func (m *Machine) doOpReturnToBlock() {
	cfr := m.MustPeekCallFrame(1)
	fv := cfr.Func
	ft := fv.GetType(m.Store)
	numParams := len(ft.Params)
	numResults := len(ft.Results)
	fblock := m.Blocks[cfr.NumBlocks] // frame +1
	results := m.PeekValues(numResults)
	for i := range numResults {
		rtv := results[i]
		dst := &fblock.Values[numParams+i]
		hiv, _ := dst.V.(*HeapItemValue)
		if hiv != nil {
			dst = &hiv.Value
		}
		// `return r` of the named result r keeps r itself, so pointers
		// into r still see what the deferred calls write.
		if dst.V != rtv.V {
			rtv = rtv.Copy(m.Alloc, m.Store)
		}
		fblock.Values[numParams+i].AssignToBlock(rtv)
	}
	m.PopValues(numResults)
}

// doOpReturnConvert converts the results of `return f()` to the types the
// function declares, so convertValue's realm checks run on them, as on T(x).
func (m *Machine) doOpReturnConvert() {
	s := m.PopStmt().(*ReturnStmt)
	m.convertTopValues(s.GetAttribute(ATTR_ASSIGN_CONVERT).([]Type))
}

// convertResultsPassedAsArgs converts f's results in `g(f())` to g's parameter
// types, so convertValue's realm checks run on them, as on T(x).
func (m *Machine) convertResultsPassedAsArgs(cx *CallExpr) {
	// One argument expression for several arguments is g(f()), the only call
	// that carries ATTR_ASSIGN_CONVERT, so other calls skip the lookup.
	if len(cx.Args) == 1 && cx.NumArgs > 1 {
		if convertTo, ok := cx.GetAttribute(ATTR_ASSIGN_CONVERT).([]Type); ok {
			m.convertTopValues(convertTo)
		}
	}
}

// convertTopValues converts each of the last values on the stack to its entry
// in convertTo, skipping nil entries, in place so the GC still sees them.
func (m *Machine) convertTopValues(convertTo []Type) {
	values := m.PeekValues(len(convertTo))
	for i, targetType := range convertTo {
		if targetType != nil {
			m.copyAndConvert(&values[i], targetType)
		}
	}
}

// copyAndConvert replaces *tv with a converted copy, as T(x) does, so a later
// write to the original does not show through.
func (m *Machine) copyAndConvert(tv *TypedValue, targetType Type) {
	*tv = tv.Copy(m.Alloc, m.Store)
	m.convertValue(tv, targetType)
}

// rangeSource says what a range loop goes over.
type rangeSource int

const (
	listElement rangeSource = iota // a slice or an array
	mapEntry                       // a map
)

// assignRangeIteration writes one loop turn's key and value into the loop
// variables. It converts both before writing either, so a refused conversion
// writes neither. converts is false when preprocess recorded no conversion on
// the loop's key or value, which spares the lookups.
func (m *Machine) assignRangeIteration(bs *bodyStmt, hasKey, hasValue, converts bool, key, value TypedValue, source rangeSource) {
	// Only `=` can need a conversion: `:=` makes variables of the right type.
	var convertKeyTo, convertValueTo Type
	keyCanOverwriteValue := false
	if bs.Op == ASSIGN {
		if hasKey && converts {
			convertKeyTo = conversionRecordedOn(bs.Key)
		}
		if hasValue && converts {
			convertValueTo = conversionRecordedOn(bs.Value)
		}
		// Writing the key can change what v came from: the element in `for
		// s[1].N, v = range s`, the map entry in `for m[k], v = range m`. Not
		// when the key is a plain variable, or v a number, a bool or a nil.
		_, keyIsName := bs.Key.(*NameExpr)
		keyCanOverwriteValue = hasValue && bs.Key != nil && !keyIsName && value.V != nil
	}
	// A copy or a converted value is new and held only in a Go variable the GC
	// can't see, and so is a map value whose entry the key write replaces:
	// anchor them until the loop variables hold them.
	var anchored []TypedValue
	if convertKeyTo != nil || convertValueTo != nil || keyCanOverwriteValue {
		switch source {
		case listElement: // the key is an int, which never converts
			anchored = make([]TypedValue, 1)
			m.Alloc.PushAnchor(anchored)
			// copyAndConvert copies too, so copy here only when nothing converts.
			if convertValueTo == nil && keyCanOverwriteValue {
				value = value.Copy(m.Alloc, m.Store)
			}
			anchored[0] = value
			if convertValueTo != nil {
				m.copyAndConvert(&anchored[0], convertValueTo)
			}
			value = anchored[0]
		case mapEntry:
			anchored = make([]TypedValue, 2)
			m.Alloc.PushAnchor(anchored)
			anchored[0] = key
			if convertKeyTo != nil {
				m.copyAndConvert(&anchored[0], convertKeyTo)
			}
			anchored[1] = value
			if convertValueTo != nil {
				m.copyAndConvert(&anchored[1], convertValueTo)
			}
			key, value = anchored[0], anchored[1]
		}
	}
	if hasKey {
		m.assignRangeTarget(bs.Op, bs.Key, key)
	}
	if source == mapEntry && anchored != nil {
		// The key target holds the key now: clear its slot, or a GC during
		// the value write counts the key twice.
		anchored[0] = TypedValue{}
	}
	if hasValue {
		m.assignRangeTarget(bs.Op, bs.Value, value)
	}
	if anchored != nil {
		m.Alloc.PopAnchor()
	}
}

// assignRangeTarget writes tv into a loop's key or value target, such as v or
// s[i].
func (m *Machine) assignRangeTarget(op Word, target Expr, tv TypedValue) {
	switch op {
	case ASSIGN:
		m.PopAsPointer(target).Assign2(m, m.Alloc, m.Store, m.Realm, tv, false)
	case DEFINE:
		ptr := m.LastBlock().GetPointerToMaybeHeapDefine(m.Store, target.(*NameExpr))
		ptr.TV.Assign(m.Alloc, m.Store, tv, false)
	default:
		panic("should not happen")
	}
}

// conversionRecordedOn returns the type a value written to this range key or
// value converts to, as the preprocessor recorded it, or nil.
func conversionRecordedOn(target Expr) Type {
	// recordRangeConversions stores one type here, as a one-element list.
	if convertTo, ok := target.GetAttribute(ATTR_ASSIGN_CONVERT).([]Type); ok {
		return convertTo[0]
	}
	return nil
}

// isDirectValMethodCall reports whether cx calls a value-receiver method
// selected in place (x.M(...)), whose receiver doOpSelector left uncopied.
func isDirectValMethodCall(cx *CallExpr) bool {
	sx, ok := cx.Func.(*SelectorExpr)
	return ok && (sx.Path.Type == VPValMethod || sx.Path.Type == VPDerefValMethod)
}

func isStructOrArrayValue(v Value) bool {
	switch v.(type) {
	case *StructValue, *ArrayValue:
		return true
	}
	return false
}

// methodValueBinder returns the realm stamp and read-only stretch scratch of a
// method value being called, or zeroes for a plain x.M(...) call: that one is
// bound and called in one step by the current realm, so it has no earlier
// binder to return to.
func methodValueBinder(cx *CallExpr, bmv *BoundMethodValue) (PkgID, uint32) {
	if sx, ok := cx.Func.(*SelectorExpr); ok && sx.Path.IsMethod() {
		return PkgID{}, 0
	}
	if bmv.GetIsReal() {
		// A persisted method value may have been stripped of a foreign binder
		// before being stored under this realm's PkgID; never grant it its
		// storage realm's binder authority on reload.
		return viewOnlyPkgID, 0
	}
	return bmv.ObjectInfo.ID.PkgID, bmv.ObjectInfo.scratch
}

// assignRevived sets revive()'s result to v, or to the refusal message when
// v holds another realm's value that cannot be copied here, so revive still
// returns instead of the refusal escaping past it.
func (m *Machine) assignRevived(resx *TypedValue, v TypedValue) {
	depth := m.Alloc.AnchorDepth()
	defer func() {
		if r := recover(); r != nil {
			rc, ok := r.(copyRefusalError)
			if !ok {
				panic(r)
			}
			m.Alloc.TruncateAnchors(depth)
			*resx = typedString(string(rc))
		}
	}()
	resx.Assign(m.Alloc, m.Store, v, false)
}

func (m *Machine) doOpReturnCallDefers() {
	cfr := m.MustPeekCallFrame(1)
	dfr, ok := cfr.PopDefer()
	if !ok {
		// Done with defers.
		m.ForcePopOp()
		// If still in panic state pop this frame so doOpPanic2() will
		// try doOpReturnCallDefers() in the previous frame.
		if m.Exception != nil {
			// If crossing a realm boundary find the revive frame
			// for transaction revival.
			if m.isPanicBoundary(cfr) {
				cfr := m.PopUntilLastReviveFrame()
				if cfr == nil {
					// or abort the transaction.
					panic(m.makeUnhandledPanicError())
				}
				m.PopFrameAndReturn()
				// assign exception as return of revive(), reset first.
				resx := m.PeekValue(1)
				ex := m.Exception
				m.Exception = nil
				m.assignRevived(resx, ex.Value)
				return
			}
			// Handle panic by calling OpReturnCallDefers on
			// the next (last) call frame)
			m.popFrameRestore()
			m.PushOp(OpPanic2)
		} else {
			// Otherwise continue with the return process,
			// OpReturnFromBlock needs frame, don't pop here.
			m.PushOp(OpReturnFromBlock)
		}
		return
	}

	// Resolve the deferred callable, mirroring doOpPrecall's dispatch.
	var fv *FuncValue
	var recv TypedValue // receiver for PushFrameCall: the bound receiver, or zero for a plain func
	var bindPID PkgID
	var bindScratch uint32
	var plainEmbed bool
	switch cv := dfr.Callable.(type) {
	case *FuncValue:
		fv = cv // plain func: no receiver, recv stays zero
	case *BoundMethodValue:
		bindPID, bindScratch = methodValueBinder(&dfr.Source.Call, cv)
		// A lazy interface bind resolves its concrete method + receiver now, at
		// the deferred call — Go's call-time dispatch on the operand's current
		// value (nil derefs raise within the walk, caught by the Run loop). A
		// resolved bind uses the receiver captured at the defer statement.
		if cv.IsLazy() {
			fv, recv, plainEmbed = resolveLazyBound(m, cv)
		} else {
			fv, recv = cv.Func, dfr.Args[0]
		}
	default: // nil (deferred a nil func value)
		m.pushPanic(typedRuntimeError("runtime error: defer called a nil function"))
		return
	}

	// Call last deferred call.
	ft := fv.GetType(m.Store)
	m.incrCPU(OpCPUSlopeCallParam*int64(len(ft.Params)) +
		OpCPUSlopeCallCapture*int64(len(fv.Captures)))
	bmv, bound := dfr.Callable.(*BoundMethodValue)
	lazy := bound && bmv.IsLazy()
	// Another realm's value receiver, snapshotted at the defer as its owner
	// (copyRecvAsOwner), is copied again under the callee, as a direct call.
	uncopied := lazy || bound && isDirectValMethodCall(&dfr.Source.Call) &&
		m.Alloc.refusedCopy(recv.T) != nil
	m.pushFrameCall(&dfr.Source.Call, fv, recv, bindPID, bindScratch, true, uncopied, bmv.plainIfaceBindPkg(), plainEmbed)
	if bound { // copied under the callee's realm, as in doOpPrecall
		if uncopied {
			recv = copyCallRecv(m.Alloc, m.Store, recv)
		} else {
			recv = m.copyBoundReceiver(bmv, recv)
		}
		m.LastFrame().Receiver = recv
		dfr.Args[0] = recv // the param-binding loop below reads dfr.Args
	}
	// NOTE: the following logic is largely duplicated in doOpCall().
	// Push final empty *ReturnStmt;
	// TODO: transform in preprocessor instead.
	// NOTE: m.PushOp(OpReturn) doesn't handle defers.
	m.PushStmt(gReturnStmt)
	m.PushOp(OpExec)
	// Convert if variadic argument.
	// Create new block scope for defer.
	pb := fv.GetParent(m.Store)
	b := m.acquireBlock(fv.GetSource(m.Store), pb)
	// Copy values from captures.
	if len(fv.Captures) != 0 {
		if len(fv.Captures) > len(b.Values) {
			panic("should not happen, length of captured variables must not exceed the number of values")
		}
		for i := range fv.Captures {
			b.Values[len(b.Values)-len(fv.Captures)+i] = fv.Captures[i].Copy(m.Alloc, m.Store)
		}
	}
	m.PushBlock(b)
	m.resolveNativeBody(fv)
	if fv.nativeBody == nil {
		fbody := fv.GetBodyFromSource(m.Store)
		// Exec body.
		b.bodyStmt = bodyStmt{
			Body:          fbody,
			BodyLen:       len(fbody),
			NextBodyIndex: -2,
		}
		m.PushOp(OpBody)
		m.PushStmt(b.GetBodyStmt())
	} else {
		// Call native function.
		m.PushValue(TypedValue{
			T: ft,
			V: fv,
		})
		m.PushOp(OpCallDeferNativeBody)
	}
	m.handOffLends(m.LastFrame(), dfr.Args)
	if fv.PkgPath == uversePkgPath && fv.Name == "revive" {
		// defer revive(func(){...}) runs its literal in place, as revive does.
		m.lendArgs(m.LastFrame(), nil, dfr.Args)
	}
	// Assign parameters in forward order.
	for i, arg := range dfr.Args {
		// We need to define, but b was already populated
		// with new empty heap items, so AssignToBlock is
		// faster.
		b.Values[i].AssignToBlock(arg)
	}
	// AFTER the parameters are in the block, because this reads `cur` out of
	// it. A deferred crossing call takes the identity of the frame that
	// deferred it — the same frame its arguments were evaluated in — exactly
	// as the undeferred call would. Without this a deferred `target(cur)` ran
	// with no identity installed and no check, while the identical undeferred
	// call was refused.
	m.installInheritedCur(m.LastFrame(), fv, b)
	// Match doOpPrecall: a deferred crossing call must run OpEnterCrossing
	// before its body so fr.DidCrossing is set (making topCrossingCur see the
	// deferred frame and verifying the crossing ancestor chain).
	if fv.IsCrossing() {
		m.PushOp(OpEnterCrossing)
	}
}

// ft: the (bound) func type.
// numArgs: number of arguments provided.
// isVarg: true if called with ...varg.
// recv: receiver if bound otherwise undefined.
// Returns a slice of parameters with receiver (if any) and varg conversion.
// For bound method calls the returned slice is 1 greater than len(ft.Params).
// Constructed varg slice is allocated, but the result slice is not.
// hold: the realm handing the arguments over; function values it does not
// hold for arrive with no maker.
func (m *Machine) popCopyArgs(ft *FuncType, numArgs int, isVarg bool, recv TypedValue, hold PkgID) []TypedValue {
	pts := ft.Params
	numParams := len(pts)
	isMethod := 0
	if !recv.IsUndefined() {
		isMethod = 1
	}
	args := make([]TypedValue, isMethod+numParams)
	// args is a Go local, and every PopCopyValues below writes fresh copies
	// into it. Anchor it so a GC triggered by one argument's copy still
	// counts the arguments already copied; otherwise f(a, a, ..., a) frees
	// its own headroom once per argument. The caller assigns args into the
	// call block without allocating, so dropping the anchor on return is
	// safe — GC only runs from Allocate. See Allocator.anchors.
	m.Alloc.PushAnchor(args)
	lastOver, lastHold := m.Alloc.handOver, m.Alloc.handHold
	m.Alloc.handOver, m.Alloc.handHold = true, hold
	defer func() {
		m.Alloc.handOver, m.Alloc.handHold = lastOver, lastHold
		m.Alloc.PopAnchor()
	}()
	if isMethod == 1 {
		args[0] = m.Alloc.stripDeep(recv, hold)
	}
	nvar := numArgs - (numParams - 1)
	if ft.HasVarg() {
		if isVarg {
			// Do nothing special, last arg type is already slice
			// type called with form fncall(?, vargs...)
			if debug {
				if nvar != 1 {
					panic("should not happen")
				}
			}
		} else {
			// Convert variadic argument to slice argument.
			// Convert last nvar to slice.
			list := make([]TypedValue, nvar)
			m.Alloc.PushAnchor(list)
			m.PopCopyValues(list)
			varg := m.Alloc.NewSliceFromList(list)
			// Pop non-receiver non-varg args.
			m.PopCopyValues(args[isMethod : isMethod+numParams-1])
			// Set varg slice.
			vart := pts[numParams-1].Type.(*SliceType)
			args[isMethod+numParams-1] = TypedValue{
				T: vart,
				V: varg,
			}
			// varg is reachable through args now, which stays anchored
			// until this function returns.
			m.Alloc.PopAnchor()
			return args
		}
	}
	// Pop non-receiver args.
	m.PopCopyValues(args[isMethod:])
	return args
}

func (m *Machine) doOpDefer() {
	cfr := m.MustPeekCallFrame(1)
	ds := m.PopStmt().(*DeferStmt)
	// NumArgs, not len(Args): for an embedded multi-value call the single
	// arg expression leaves len(Call.Args[0].Results) operands on the stack
	// (nodes.go: "len(Args) or len(Args[0].Results)"). Using len(Args) here
	// peeked the wrong slot, so `defer f(g())` with a multi-result g bound
	// the deferred call to one of g's results instead of to f.
	numArgs := ds.Call.NumArgs
	// A deferred call skips doOpPrecall, so convert here, while m.Realm is
	// still the deferring realm.
	m.convertResultsPassedAsArgs(&ds.Call)
	// Peek func to get type.
	ftv := m.PeekValue(numArgs + 1)
	hold, _ := m.Alloc.holdRealm()
	// Push defer.
	dfr := Defer{Source: ds}
	switch cv := ftv.V.(type) {
	case *FuncValue:
		dfr.Callable = cv
		dfr.Args = m.popCopyArgs(
			baseOf(ftv.T).(*FuncType),
			numArgs,
			ds.Call.Varg,
			TypedValue{},
			hold,
		)
	case *BoundMethodValue:
		// Args (and the receiver/operand) are captured now, at the defer
		// statement. For a lazy interface bind, dispatch is resolved at the
		// deferred call (Go's call-time dispatch — see doOpReturnCallDefers);
		// for a resolved bind, args[0] holds the copied receiver.
		dfr.Callable = cv
		dfr.Args = m.popCopyArgs(
			baseOf(ftv.T).(*FuncType),
			numArgs,
			ds.Call.Varg,
			cv.Receiver,
			hold,
		)
	case nil:
		// deferred a nil func value; raised as call-of-nil at the deferred call.
		m.PopValues(numArgs)
	default:
		// Returns before the pop below, so discard the func value and its
		// arguments here.
		m.PopValues(numArgs + 1)
		m.pushPanic(typedString(fmt.Sprintf("invalid defer function call: %v", cv)))
		return
	}
	cfr.PushDefer(dfr)
	// The record and its Args live until the frame returns, but popCopyArgs
	// and PushDefer allocate them as plain Go memory. Count them after
	// PushDefer, so a GC triggered by this call already sees them in the frame.
	m.Alloc.AllocateDefer(int64(len(dfr.Args)))
	m.PopValue() // pop func
}

// Build exception string just as go, separated by \n\t.
// TODO: deprecate UnhandledPanicError and just use the Exception.
// (use a field to mark transaction abort)
func (m *Machine) makeUnhandledPanicError() UnhandledPanicError {
	if m.BoundedPanicRender {
		return UnhandledPanicError{
			Descriptor: BoundedSprintException(m.Exception, m, BoundedRenderBytes),
		}
	}
	numExceptions := m.Exception.NumExceptions()
	// Collect exceptions in chronological (outer-to-inner) order, then
	// stream them into a single strings.Builder. Each Exception.Fprint
	// charges output gas per flushed chunk, so the per-tx gas budget
	// bounds the total descriptor size.
	ordered := make([]*Exception, numExceptions)
	last := m.Exception
	for i := range numExceptions {
		ordered[numExceptions-1-i] = last
		last = last.Previous
	}
	var b strings.Builder
	b.Grow(128)
	for i, ex := range ordered {
		if i > 0 {
			b.WriteString("\n\t")
		}
		ex.Fprint(&b, m)
	}
	return UnhandledPanicError{
		Descriptor: b.String(),
	}
}

func (m *Machine) doOpPanic2() {
	if m.Exception == nil {
		panic("should not happen")
	}
	cfr := m.PopUntilLastCallFrame()
	if cfr == nil {
		// If we can't find a call frame, we're in a corrupted state.
		// This can happen during init functions with realm calls.
		// Return the original exception as an unhandled panic.
		panic(m.makeUnhandledPanicError())
	}
	m.PushOp(OpReturnCallDefers)
}
