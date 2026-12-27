package gnolang

import (
	"strings"
	"unicode/utf8"
)

// The texts of the write rule's refusals, each `<what was refused> (<do this
// instead>)`; interrealm_refusals_test.go checks every refusal site uses one of these.

const (
	// /p/ code writes an object another realm owns; then the target expression.
	refuseLibWrite = "cannot modify object owned by another realm from library code (call a crossing function of the owning realm): "
	// After the realm path: a function value called by value with no live loan writes.
	refuseByValue = "'s code is read-only here: a function value writes only when passed directly as a literal to a trusted call (otherwise give it a cur realm parameter and call it with cross): "
	// After the realm path: the realm's own code, entered without crossing, writes.
	refuseUncrossed = "'s code was entered without crossing and is read-only (call its crossing function): "
	// Any other refused write: another realm's or a /p/ package's object, or
	// the realm's own object inside code that runs view-only.
	refuseTainted = "cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): "
	// At save: an object a read-only stretch wrote would be stored.
	refuseStoreUncrossed = "%s: an object written by read-only code would be stored (do the write in a crossing function of %s, called with cross)"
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

type userExprWriter struct {
	sb      strings.Builder
	clipped bool
}

func (w *userExprWriter) write(s string) {
	const maxUserExprBytes = 128
	if w.clipped || len(s) == 0 {
		return
	}
	rem := maxUserExprBytes - w.sb.Len()
	if rem <= 0 {
		w.clipped = true
		return
	}
	if len(s) > rem {
		cut := rem
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		w.sb.WriteString(s[:cut])
		w.clipped = true
		return
	}
	w.sb.WriteString(s)
}

// userExprString renders x in source-like form for user-facing diagnostics,
// stripping preprocessed slot markers like <VPBlock(1,0)> and (const (ref(...))).
// Output and recursion are strictly bounded so repeated recoverable panics
// cannot trigger unmetered CPU or memory amplification.
func userExprString(x Expr, curPkgPath string) string {
	if x == nil {
		return ""
	}
	var w userExprWriter
	w.writeExpr(x, curPkgPath, 0)
	if w.clipped {
		w.sb.WriteString("...")
	}
	return w.sb.String()
}

func (w *userExprWriter) writeExpr(x Expr, curPkgPath string, depth int) {
	const (
		maxUserExprBytes = 128
		maxUserExprDepth = 16
	)
	if x == nil || w.clipped {
		return
	}
	if depth >= maxUserExprDepth {
		w.clipped = true
		return
	}
	switch ex := x.(type) {
	case *NameExpr:
		w.write(string(ex.Name))
	case *BasicLitExpr:
		w.write(ex.Value)
	case *ConstExpr:
		if rv, ok := ex.V.(RefValue); ok && rv.PkgPath != "" {
			w.write(rv.PkgPath)
			return
		}
		if tv, ok := ex.V.(TypeValue); ok && tv.Type != nil {
			w.write(qualTypeString(tv.Type))
			return
		}
		if ex.Source != nil {
			w.writeExpr(ex.Source, curPkgPath, depth+1)
			return
		}
		if sv, ok := ex.V.(StringValue); ok {
			s := string(sv)
			if len(s) > maxUserExprBytes {
				w.write(`"`)
				w.write(s)
				w.clipped = true
				return
			}
		}
		w.write(ex.String())
	case *constTypeExpr:
		if ex.Type == nil {
			w.write("nil")
			return
		}
		w.write(qualTypeString(ex.Type))
	case *FuncHandleExpr:
		w.writeExpr(ex.X, curPkgPath, depth+1)
	case *FuncLitExpr:
		w.write("func(...)")
	case *SelectorExpr:
		if cx, ok := ex.X.(*ConstExpr); ok {
			if rv, ok := cx.V.(RefValue); ok && rv.PkgPath != "" {
				if curPkgPath != "" && rv.PkgPath == curPkgPath {
					w.write(string(ex.Sel))
					return
				}
				w.write(rv.PkgPath)
				w.write(".")
				w.write(string(ex.Sel))
				return
			}
		}
		w.writeExpr(ex.X, curPkgPath, depth+1)
		w.write(".")
		w.write(string(ex.Sel))
	case *StarExpr:
		w.write("*")
		w.writeExpr(ex.X, curPkgPath, depth+1)
	case *RefExpr:
		w.write("&")
		w.writeExpr(ex.X, curPkgPath, depth+1)
	case *IndexExpr:
		w.writeExpr(ex.X, curPkgPath, depth+1)
		w.write("[")
		w.writeExpr(ex.Index, curPkgPath, depth+1)
		w.write("]")
	case *SliceExpr:
		w.writeExpr(ex.X, curPkgPath, depth+1)
		w.write("[")
		if ex.Low != nil {
			w.writeExpr(ex.Low, curPkgPath, depth+1)
		}
		w.write(":")
		if ex.High != nil {
			w.writeExpr(ex.High, curPkgPath, depth+1)
		}
		if ex.Max != nil {
			w.write(":")
			w.writeExpr(ex.Max, curPkgPath, depth+1)
		}
		w.write("]")
	case *UnaryExpr:
		w.write(ex.Op.TokenString())
		if _, isBin := ex.X.(*BinaryExpr); isBin {
			w.write("(")
			w.writeExpr(ex.X, curPkgPath, depth+1)
			w.write(")")
			return
		}
		w.writeExpr(ex.X, curPkgPath, depth+1)
	case *BinaryExpr:
		if _, isBin := ex.Left.(*BinaryExpr); isBin {
			w.write("(")
			w.writeExpr(ex.Left, curPkgPath, depth+1)
			w.write(")")
		} else {
			w.writeExpr(ex.Left, curPkgPath, depth+1)
		}
		w.write(" ")
		w.write(ex.Op.TokenString())
		w.write(" ")
		if _, isBin := ex.Right.(*BinaryExpr); isBin {
			w.write("(")
			w.writeExpr(ex.Right, curPkgPath, depth+1)
			w.write(")")
		} else {
			w.writeExpr(ex.Right, curPkgPath, depth+1)
		}
	case *CallExpr:
		w.writeExpr(ex.Func, curPkgPath, depth+1)
		if len(ex.Args) == 0 {
			w.write("()")
		} else {
			w.write("(...)")
		}
	case *TypeAssertExpr:
		w.writeExpr(ex.X, curPkgPath, depth+1)
		if ex.Type == nil {
			w.write(".(type)")
			return
		}
		w.write(".(")
		if ex.IsMut() {
			var tw userExprWriter
			tw.writeExpr(ex.Type, curPkgPath, depth+1)
			ts := tw.sb.String()
			if !strings.HasPrefix(ts, "mut ") {
				w.write("mut ")
			}
			w.write(ts)
			if tw.clipped {
				w.clipped = true
			}
		} else {
			w.writeExpr(ex.Type, curPkgPath, depth+1)
		}
		w.write(")")
	case *CompositeLitExpr:
		if ex.Type != nil {
			w.writeExpr(ex.Type, curPkgPath, depth+1)
		}
		w.write("{...}")
	default:
		if tv, ok := x.GetAttribute(ATTR_TYPE_VALUE).(Type); ok && tv != nil {
			w.write(BoundedTypeText(tv, maxUserExprBytes))
			return
		}
		w.write("<expr>")
	}
}
