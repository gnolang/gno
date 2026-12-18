package gnolang

import "fmt"

// The texts of the write rule's refusals, each `<what was refused> (<do this
// instead>)`; interrealm_refusals_test.go checks every refusal site uses one of these.

const (
	// /p/ code writes an object another realm owns; then the target expression.
	refuseLibWrite = "cannot modify object owned by another realm from library code (call a crossing function of the owning realm): "
	// After the realm path: a function value called by value with no live loan writes.
	refuseByValue = "'s code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): "
	// After the realm path: the realm's own code, entered without crossing, writes.
	refuseUncrossed = "'s code was entered without crossing and is read-only (call its crossing function): "
	// Any other refused write: another realm's or a /p/ package's object, or
	// the realm's own object inside code that runs view-only.
	refuseTainted = "cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): "
	// At save: an object a read-only stretch wrote would be stored.
	refuseStoreUncrossed = "%s: an object written by read-only code would be stored (do the write in a crossing function of %s, called with cross)"
	// A method that read-only code runs because it was called through a plain
	// interface writes; the method, the interface twice, then the target.
	refusePlainIface = "method %s was called through plain interface %s, so it runs read-only (take it as mut %s): "
	// The same, reached as a method value, an embedded field or from gno 0.9 code.
	refusePlainIfaceHop = "method %s was reached through a plain interface, so it runs read-only (call it through a mut interface in gno 0.10 code; an embedded interface field needs mut too): "
	// A plain function is called with cross.
	refuseNotCrossing = "cannot cross-call a non-crossing function %s.%v from %s"
	// Another realm's crossing function, reached by value, is called with cur.
	refuseExternalCur = "cannot cur-call to external realm function %s.%v from %s"
	// The same, found when the package is deployed.
	refuseExternalCurDeploy = "cannot cur-call to external realm function %s.%v from %v"
	// append, copy or delete writes into a read-only slice or map.
	refuseAppend = "cannot append to readonly tainted slice"
	refuseCopy   = "cannot copy to readonly tainted slice"
	refuseDelete = "cannot delete from readonly tainted map"
	// Another realm's stored value is converted to another mutable type.
	refuseConvStored = "illegal conversion of readonly or externally stored value"
	// A value is converted to a type another realm declares.
	refuseConvForeign = "illegal conversion to external realm type"
	// A /p/ package's own state is written after its init.
	refuseImmutablePkg = "cannot mutate %s: package is immutable post-init"
)

// refusal is one refusal of the write rule: its text, when it fires and what
// to do; master marks a text kept byte-identical to master's.
type refusal struct {
	text, when, fix string
	master          bool
}

// refusals lists every constant above; the docs table is generated from it.
var refusals = []refusal{
	{refuseLibWrite,
		"/p/ code writes an object another realm owns",
		"Call a crossing function of the realm that owns the object; a plain function of it is refused too.",
		false},
	{refuseByValue,
		"a function value called by value with no live loan writes",
		"Give it a cur realm parameter and call it with cross.",
		false},
	{refuseUncrossed,
		"a realm's own code, entered without crossing, writes",
		"Call its crossing function.",
		false},
	{refuseTainted,
		"any other refused write: to another realm's, a /p/ package's or a standard-library package's object, or to your realm's own object in code that runs view-only",
		"Another realm's object: call a crossing function of that realm. Your realm's own object, made read-only because a function value or a library you passed it to does the write: do the write in your own named function, pass the callback in place, or import the writing method's package directly. A /p/ package's object cannot be written after its init: keep state that changes in a realm. A standard-library package's object cannot be written by realm code: copy the value, and any slice or map inside it that you change, and change the copy.",
		false},
	{refuseStoreUncrossed,
		"at save, an object that read-only code wrote would be stored",
		"Do the write in a crossing function of the realm that stores it, called with cross. A stored function value that writes: give it a cur realm parameter. A write by a /p/ method value or a package-variable initializer: move it into a crossing function of the realm, such as init(cur realm).",
		false},
	{refusePlainIface,
		"a method with a mut receiver, called through a plain interface, writes",
		"Take the interface as mut I wherever the method changes its receiver (a reader, writer, hash, random source or cipher); keep plain I for read-only use.",
		false},
	{refusePlainIfaceHop,
		"the same, when the method was reached as a method value of a plain interface, through an embedded interface field not typed mut, or from gno 0.9 code",
		"Call it through a mut interface from gno 0.10 code, and type an embedded interface field mut.",
		false},
	{refuseNotCrossing,
		"a plain function is called with cross",
		"Call it without cross.",
		true},
	{refuseExternalCur,
		"another realm's crossing function, reached through a function value, is called with cur",
		"The author of the code named after \"from\" changes the call to cross(cur); the sender of the transaction cannot. If that code is another realm's, use a function of it that crosses.",
		true},
	{refuseExternalCurDeploy,
		"another realm's crossing function, named in the call, is called with cur instead of cross(cur), when the package is deployed",
		"Change the call to cross(cur).",
		true},
	{refuseAppend,
		"append writes into a slice the running code may not write",
		"Another realm's slice: call a crossing function of that realm. Your realm's own slice, made read-only because a function value or a library you passed it to does the write: do the write in your own named function, pass the callback in place, or import the writing method's package directly.",
		true},
	{refuseCopy,
		"copy writes into a slice the running code may not write",
		"Another realm's slice: call a crossing function of that realm. Your realm's own slice, made read-only because a function value or a library you passed it to does the write: do the write in your own named function, pass the callback in place, or import the writing method's package directly.",
		true},
	{refuseDelete,
		"delete writes into a map the running code may not write",
		"Another realm's map: call a crossing function of that realm. Your realm's own map, made read-only because a function value or a library you passed it to does the write: do the write in your own named function, pass the callback in place, or import the writing method's package directly.",
		true},
	{refuseConvStored,
		"a stored value the running code may not write (another realm's, or your realm's own in read-only code) is converted to another mutable type, even only to read it",
		"Convert it inside a crossing function of the realm that stores it, or in your realm's own named function, or copy the value first and convert the copy.",
		true},
	{refuseConvForeign,
		"a value is converted to a type another realm declares",
		"Call a function of the realm that declares the type to make it.",
		true},
	{refuseImmutablePkg,
		"a /p/ package's own state is written after its init",
		"Keep state that changes in a realm.",
		true},
}

// refuseWrite raises the Gno panic that refuses a write to lx, whose pointer
// base is target, naming why.
func (m *Machine) refuseWrite(lx Expr, target Value) {
	m.Panic(typedString(m.readonlyAccessPanic(lx, target)))
}

// plainIfaceRefusal names the plain-interface call that made the running code
// read-only, when that is why a write to target is refused, or returns "".
func (m *Machine) plainIfaceRefusal(target Value) string {
	if !m.v3ReadOnly {
		return ""
	}
	// Another realm's object would be refused anyway: keep the general text.
	if obj, ok := target.(Object); ok && obj != nil && obj.GetIsReal() &&
		(m.Realm == nil || obj.GetObjectID().PkgID != m.Realm.ID) {
		return ""
	}
	// The call that began the active stretch is the topmost one whose caller
	// ran under another epoch.
	for i := len(m.Frames) - 1; i >= 0; i-- {
		fr := &m.Frames[i]
		if !fr.IsCall() || fr.LastV3Epoch == m.v3Epoch {
			continue
		}
		cx, _ := fr.Source.(*CallExpr)
		switch {
		case fr.v3PlainVia == viaIfaceCall && cx != nil:
			if it, ok := cx.GetAttribute(ATTR_V3_PLAIN_IFACE_CALL).(Type); ok && it != nil {
				return fmt.Sprintf(refusePlainIface, fr.Func.Name, it.String(), it.String())
			}
			return fmt.Sprintf(refusePlainIfaceHop, fr.Func.Name)
		case fr.v3PlainVia != viaNone:
			return fmt.Sprintf(refusePlainIfaceHop, fr.Func.Name)
		}
		return ""
	}
	return ""
}
