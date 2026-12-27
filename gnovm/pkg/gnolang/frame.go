package gnolang

import (
	"fmt"
	"io"
	"math"
	"strings"
)

const maxStacktraceSize = 128

//----------------------------------------
// (runtime) Frame

type Frame struct {
	// general
	Label     Name // for break/continue
	Source    Node // source of frame
	NumOps    int  // number of ops in stack
	NumValues int  // number of values in stack
	NumExprs  int  // number of exprs in stack
	NumStmts  int  // number of statements in stack
	NumBlocks int  // number of blocks in stack

	// call frame
	Func             *FuncValue    // function value
	Receiver         TypedValue    // if bound method
	NumArgs          int           // number of arguments in call
	IsVarg           bool          // is form fncall(???, vargs...)
	LastPackage      *PackageValue // previous frame's package
	LastRealm        *Realm        // previous frame's realm
	LastViewOnly     bool          // previous frame's Machine.viewOnly
	LastViewRealm    *Realm        // previous frame's Machine.viewRealm
	LastViewS3       bool          // previous frame's Machine.viewS3
	LastScratch      uint32        // previous frame's Allocator.scratch
	LastViewHold     PkgID         // previous frame's Allocator.viewHoldID
	LastCrossing     *crossingCall // previous frame's Machine.curCrossing
	LastV3ReadOnly   bool          // previous frame's Machine.v3ReadOnly (D1)
	LastV3StoredOnly bool          // previous frame's Machine.v3StoredOnly
	LastV3Epoch      uint32        // previous frame's Machine.v3Epoch (D1)
	lendTok          *lendTok      // set when a literal was lent to this frame
	WithCross        bool          // true if called like cross(fn)(...). expects crossing() after.
	DidCrossing      bool          // true if crossing() was called.
	Defers           []Defer       // deferred calls
	IsDefer          bool          // was func defer called
	IsRevive         bool          // calling revive()
	LastException    *Exception    // previous m.exception

	// Cur is the captured *.grealm pointer-typed TypedValue for crossing
	// frames; zero TypedValue for non-crossing frames. Set by doOpPrecall
	// when WithCross. Read through topCrossingCur; installCrossingCur
	// copies it into the next cross-call's cur as prev.
	Cur TypedValue

	// test info
	TestOverridden bool // bool if overridden by test SetContext.

	// numTraceCalls counts the frames up to and including this one that a
	// stacktrace lists, so Stacktrace finds them without walking the stack.
	numTraceCalls int

	// enclosingPkg is the non-stdlib trusted caller package that directly
	// entered this frame (inherited across same-package and stdlib->stdlib
	// calls, cleared at realm/view/indirection boundaries). Enables O(1)
	// R2c 2-hop trust (e.g. cford32->io, coinsort->sort, outer->ufmt) without
	// walking m.Frames.
	enclosingPkg string
}

// callerHold is the hold realm (Allocator.holdRealm) of the code that pushed
// call frame fr, as restoreRealmState would put it back.
func (fr *Frame) callerHold() PkgID {
	if fr.LastViewRealm != nil {
		return fr.LastViewRealm.ID
	}
	if fr.LastRealm != nil {
		return fr.LastRealm.ID
	}
	return fr.LastViewHold
}

func (fr Frame) String() string {
	if fr.Func != nil {
		return fmt.Sprintf("[FRAME FUNC:%v RECV:%s (%d args) %d/%d/%d/%d/%d LASTPKG:%s LASTRLM:%v WSW:%v DSW:%v ISDEFER:%v LASTEX:%v]",
			fr.Func,
			fr.Receiver,
			fr.NumArgs,
			fr.NumOps,
			fr.NumValues,
			fr.NumExprs,
			fr.NumStmts,
			fr.NumBlocks,
			fr.LastPackage.PkgPath,
			fr.LastRealm,
			fr.WithCross,
			fr.DidCrossing,
			fr.IsDefer,
			fr.LastException,
		)
	} else {
		return fmt.Sprintf("[FRAME LABEL: %s %d/%d/%d/%d/%d]",
			fr.Label,
			fr.NumOps,
			fr.NumValues,
			fr.NumExprs,
			fr.NumStmts,
			fr.NumBlocks)
	}
}

func (fr *Frame) IsCall() bool {
	return fr.Func != nil
}

func (fr *Frame) PushDefer(dfr Defer) {
	fr.Defers = append(fr.Defers, dfr)
}

func (fr *Frame) PopDefer() (res Defer, ok bool) {
	lenDefers := len(fr.Defers)
	if lenDefers > 0 {
		ok = true
		res = fr.Defers[lenDefers-1]
		fr.Defers = fr.Defers[:lenDefers-1]
	}
	return
}

func (fr *Frame) SetDidCrossing() {
	if fr.DidCrossing {
		panic("fr.DidCrossing already set")
	}
	fr.DidCrossing = true
}

func (fr *Frame) SetIsRevive() {
	if fr.IsRevive {
		panic("fr.IsRevive already set")
	}
	fr.IsRevive = true
}

//----------------------------------------
// Defer

type Defer struct {
	// Callable is the deferred callable, captured at the defer statement: a
	// *FuncValue, a *BoundMethodValue (possibly a lazy interface bind, resolved
	// at the call), or nil for a deferred nil func. doOpReturnCallDefers
	// type-switches on it, mirroring doOpPrecall.
	Callable Value
	Args     []TypedValue // arguments (Args[0] is the receiver for a bound method)
	Source   *DeferStmt   // source
}

type StacktraceCall struct {
	CallExpr *CallExpr
	IsDefer  bool
	FuncLoc  Location // func loc in which CallExpr is declared
	// FuncName is a pre-rendered display name including receiver
	// type prefix for methods (e.g. "Counter.Inc",
	// "(*pkg.Counter).Inc"); empty for anonymous functions. Used
	// only by the bounded stacktrace renderer
	// (BoundedStacktrace) — Stacktrace.String() retains the
	// existing toExprTrace-based output.
	FuncName string
}
type Stacktrace struct {
	Calls           []StacktraceCall
	NumFramesElided int
	LastLine        int
}

func (s Stacktrace) IsZero() bool {
	return s.Calls == nil && s.NumFramesElided == 0 && s.LastLine == 0
}

const stackRecursiveTraceLimit = 100

func (s Stacktrace) String() string {
	var builder strings.Builder

	for i, call := range s.Calls {
		if s.NumFramesElided > 0 && i == maxStacktraceSize/2 {
			fmt.Fprintf(&builder, "...%d frame(s) elided...\n", s.NumFramesElided)
		}
		var line int
		if i == 0 {
			line = s.LastLine
		} else {
			line = s.Calls[i-1].CallExpr.GetLine()
		}

		if call.IsDefer {
			fmt.Fprintf(&builder, "defer ")
		}
		fmt.Fprintf(&builder, "%s\n", toExprTrace(call.CallExpr, stackRecursiveTraceLimit))
		if line == -1 { // special line for native
			fmt.Fprintf(&builder, "    gonative:%s/%s\n", call.FuncLoc.PkgPath, call.FuncLoc.File)
		} else {
			fmt.Fprintf(&builder, "    %s/%s:%d\n", call.FuncLoc.PkgPath, call.FuncLoc.File, line)
		}
	}
	return builder.String()
}

func toExprTrace(ex Expr, limit int) string {
	if limit < 0 {
		return "..." // Reached recursivity limit.
	}
	switch ex := ex.(type) {
	case *CallExpr:
		s := make([]string, len(ex.Args))
		for i, arg := range ex.Args {
			s[i] = toExprTrace(arg, limit-1)
		}
		return fmt.Sprintf("%s(%s)", toExprTrace(ex.Func, limit-1), strings.Join(s, ","))
	case *BinaryExpr:
		return fmt.Sprintf("%s %s %s", toExprTrace(ex.Left, limit-1), ex.Op.TokenString(), toExprTrace(ex.Right, limit-1))
	case *UnaryExpr:
		return fmt.Sprintf("%s%s", ex.Op.TokenString(), toExprTrace(ex.X, limit-1))
	case *SelectorExpr:
		return fmt.Sprintf("%s.%s", toExprTrace(ex.X, limit-1), ex.Sel)
	case *IndexExpr:
		return fmt.Sprintf("%s[%s]", toExprTrace(ex.X, limit-1), toExprTrace(ex.Index, limit-1))
	case *StarExpr:
		return fmt.Sprintf("*%s", toExprTrace(ex.X, limit-1))
	case *RefExpr:
		return fmt.Sprintf("&%s", toExprTrace(ex.X, limit-1))
	case *CompositeLitExpr:
		lenEl := len(ex.Elts)
		if ex.Type == nil {
			return fmt.Sprintf("<elided><len=%d>", lenEl)
		}

		return fmt.Sprintf("%s<len=%d>", toExprTrace(ex.Type, limit-1), lenEl)
	case *FuncLitExpr:
		return fmt.Sprintf("%s{ ... }", toExprTrace(&ex.Type, limit-1))
	case *TypeAssertExpr:
		return fmt.Sprintf("%s.(%s)", toExprTrace(ex.X, limit-1), toExprTrace(ex.Type, limit-1))
	case *ConstExpr:
		return toConstExpTrace(ex)
	case *NameExpr, *BasicLitExpr, *SliceExpr:
		return ex.String()
	}

	return ex.String()
}

func toConstExpTrace(cte *ConstExpr) string {
	tv := cte.TypedValue

	switch bt := baseOf(tv.T).(type) {
	case PrimitiveType:
		switch bt {
		case UntypedBoolType, BoolType:
			return fmt.Sprintf("%t", tv.GetBool())
		case UntypedStringType, StringType:
			return tv.GetString()
		case IntType:
			return fmt.Sprintf("%d", tv.GetInt())
		case Int8Type:
			return fmt.Sprintf("%d", tv.GetInt8())
		case Int16Type:
			return fmt.Sprintf("%d", tv.GetInt16())
		case UntypedRuneType, Int32Type:
			return fmt.Sprintf("%d", tv.GetInt32())
		case Int64Type:
			return fmt.Sprintf("%d", tv.GetInt64())
		case UintType:
			return fmt.Sprintf("%d", tv.GetUint())
		case Uint8Type:
			return fmt.Sprintf("%d", tv.GetUint8())
		case Uint16Type:
			return fmt.Sprintf("%d", tv.GetUint16())
		case Uint32Type:
			return fmt.Sprintf("%d", tv.GetUint32())
		case Uint64Type:
			return fmt.Sprintf("%d", tv.GetUint64())
		case Float32Type:
			return fmt.Sprintf("%v", math.Float32frombits(tv.GetFloat32()))
		case Float64Type:
			return fmt.Sprintf("%v", math.Float64frombits(tv.GetFloat64()))
		}
	}

	if tv.IsTypedNil() {
		return "typed-nil"
	} else if tv.IsUndefined() {
		return "undefined"
	} else {
		return tv.V.String()
	}
}

//----------------------------------------
// Exception

// Exception represents a panic that originates from a gno program.
type Exception struct {
	Value      TypedValue
	Stacktrace Stacktrace
	Previous   *Exception
	Next       *Exception
}

// Fprint writes the exception's value to w via (*TypedValue).Fprint, so
// the output is metered against m's gas meter. Named per the stdlib
// convention: Fprint* writes to an io.Writer, Sprint* returns a string.
func (e *Exception) Fprint(w io.Writer, m *Machine) {
	e.Value.Fprint(w, m)
}

// StringWithStacktrace formats the exception as "panic: <value>\n<stacktrace>".
// Streams the value portion through the metered writer (charging output gas);
// the stacktrace is appended afterward.
func (e *Exception) StringWithStacktrace(m *Machine) string {
	var b strings.Builder
	b.Grow(128)
	b.WriteString("panic: ")
	e.Fprint(&b, m)
	b.WriteByte('\n')
	b.WriteString(e.Stacktrace.String())
	return b.String()
}

// Sprint returns the formatted exception value as a string. Thin
// wrapper around Fprint for legacy string-returning callers.
func (e *Exception) Sprint(m *Machine) string {
	var b strings.Builder
	b.Grow(64)
	e.Fprint(&b, m)
	return b.String()
}

func (e *Exception) NumExceptions() int {
	if e == nil {
		return 0
	}
	num := 1
	for ; e.Previous != nil; e = e.Previous {
		num++
	}
	return num
}

func (e *Exception) WithPrevious(e2 *Exception) *Exception {
	if e == nil {
		panic("missing exception")
	}
	if e.Previous != nil {
		panic("previous exception already exists")
	}
	if e2 == nil {
		return e
	}
	e.Previous = e2
	e2.Next = e
	return e
}

// UnhandledPanicError represents an error thrown when a panic is not handled in the realm.
type UnhandledPanicError struct {
	Descriptor string // Description of the unhandled panic.
}

func (e UnhandledPanicError) Error() string {
	return e.Descriptor
}
