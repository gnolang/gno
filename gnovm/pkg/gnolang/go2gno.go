package gnolang

/*
	This package helps parse Go code into GNO ast.  It uses go/parser, which
	may imply that the internal gc tooling found in
	`golang/src/cmd/compile/internal/gc|syntax` may not be useful for
	type-checking and static analysis.

	from `golang/src/cmd/compile/README.md`:
	> Note that the `go/*` family of packages, such as `go/parser` and
	> `go/types`, have no relation to the compiler. Since the compiler was
	> initially written in C, the `go/*` packages were developed to enable
	> writing tools working with Go code, such as `gofmt` and `vet`.

	The interpreter is written first and foremost such that we *could* use Go's
	`golang/src/cmd/compile/*` logic for type-checking.  In other words, the
	interpreter is lax and execution may (or may not!) fail if the code run is
	invalid Go code.

	Initially we will use the `go/parser` package to parse Go code and by
	default configure the Machine to perform run-time assertions such as
	type-checking.  Code parsed from `go/parser` that would fail static
	analysis in Go should fail at run-time with the configuration but otherwise
	behave identically.

	This lets us extend the language (e.g. a new kind like the Type kind may
	become available in the Gno language), and helps us plan to transition to
	the final implementation of the Gno parser which should be written in pure
	Gno.  Callers of the interpreter have the option of using the
	`golang/src/cmd/compile/*` package for vetting code correctness.
*/

import (
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"reflect"
	"strconv"
	"strings"

	"github.com/davecgh/go-spew/spew"
	"github.com/gnolang/gno/gnovm/pkg/parser"
	"github.com/gnolang/gno/tm2/pkg/errors"
	"github.com/gnolang/gno/tm2/pkg/store/types"
)

func (m *Machine) MustReadFile(path string) *FileNode {
	n, err := m.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return n
}

func (m *Machine) isInterrealmV3Context() bool {
	if EnableInterrealmV3Check {
		return true
	}
	if m == nil || m.Package == nil || m.Store == nil {
		return false
	}
	return isPackageV3(m.Store, m.Package.PkgPath)
}

func (m *Machine) MustParseFile(fname string, body string) *FileNode {
	n, err := m.ParseFile(fname, body)
	if err != nil {
		panic(err)
	}
	return n
}

func (m *Machine) MustParseFileVersion(fname string, body string, v3 bool) *FileNode {
	n, err := m.ParseFileVersion(fname, body, v3)
	if err != nil {
		panic(err)
	}
	return n
}

func (m *Machine) ReadFile(path string) (*FileNode, error) {
	bz, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	body := string(bz)
	v3 := m.isInterrealmV3Context() || (strings.HasSuffix(path, "_filetest.gno") && HasInterrealmV3Directive(body))
	if !v3 && path != "" {
		dir := "."
		if idx := strings.LastIndexAny(path, "/\\"); idx >= 0 {
			if idx == 0 {
				dir = path[:1]
			} else {
				dir = path[:idx]
			}
		}
		v3 = DirIsInterrealmV3(dir)
	}
	return m.ParseFileVersion(path, body, v3)
}

func (m *Machine) ParseExpr(code string) (expr Expr, err error) {
	v3 := m.isInterrealmV3Context()
	var (
		fset  = token.NewFileSet()
		x     ast.Expr
		quals map[int]parser.TypeQual
	)
	if v3 {
		var stripped []byte
		stripped, quals = parser.ScanTypeQualifiers([]byte(code))
		x, err = parser.ParseExprFrom2(fset, "", stripped, 0, newParserCallback(m))
	} else {
		x, err = parser.ParseExpr2(code, newParserCallback(m))
	}
	if err != nil {
		return nil, err
	}
	if err := checkCopies(x, len(code)); err != nil {
		return nil, err
	}

	// recover from Go2Gno.
	// NOTE: Go2Gno is best implemented with panics due to inlined toXYZ() calls.
	defer func() {
		if r := recover(); r != nil {
			if rerr, ok := r.(error); ok {
				err = errors.Wrap(rerr, "parsing expression")
			} else {
				err = errors.New(fmt.Sprintf("%v", r)).Stacktrace()
			}
			return
		}
	}()
	// Preserve empty fset for spans when no mut/scoped qualifiers are present
	// (matching original ParseExpr2 behavior where ParseExpr spans are :0:0).
	if len(quals) == 0 {
		return Go2Gno(token.NewFileSet(), x, nil).(Expr), nil
	}
	// parse with Go2Gno.
	return go2gnoWithQuals(fset, x, nil, quals).(Expr), nil
}

func (m *Machine) MustParseExpr(code string) Expr {
	x, err := m.ParseExpr(code)
	if err != nil {
		panic(err)
	}
	return x
}

func (m *Machine) ParseStmts(code string) (stmts []Stmt, err error) {
	// Go only parses exprs and files,
	// so wrap in a func body.
	fset := token.NewFileSet()
	v3 := m.isInterrealmV3Context()
	code = fmt.Sprintf("func(){%s}\n", code)
	var (
		x     ast.Expr
		quals map[int]parser.TypeQual
	)
	if v3 {
		var stripped []byte
		stripped, quals = parser.ScanTypeQualifiers([]byte(code))
		x, err = parser.ParseExprFrom2(fset, "<repl>", stripped, parser.SkipObjectResolution, newParserCallback(m))
	} else {
		x, err = parser.ParseExprFrom2(fset, "<repl>", code, parser.SkipObjectResolution, newParserCallback(m))
	}
	if err != nil {
		return nil, err
	}
	if err := checkCopies(x, len(code)); err != nil {
		return nil, err
	}
	gostmts := x.(*ast.FuncLit).Body.List

	// recover from Go2Gno.
	// NOTE: Go2Gno is best implemented with panics due to inlined toXYZ() calls.
	defer func() {
		if r := recover(); r != nil {
			if rerr, ok := r.(error); ok {
				err = rerr
			} else {
				err = fmt.Errorf("%v", r)
			}
			return
		}
	}()

	// parse with Go2Gno.
	for _, gostmt := range gostmts {
		var stmt Stmt
		nn := go2gnoWithQuals(fset, gostmt, nil, quals)
		switch nn := nn.(type) {
		case Stmt:
			stmt = nn
		case Expr:
			stmt = &ExprStmt{X: nn}
		default:
			panic(fmt.Sprintf(
				"unexpected AST type %v (%T)", nn, nn))
		}
		stmts = append(stmts, stmt)
	}
	return stmts, nil
}

func (m *Machine) MustParseStmts(code string) []Stmt {
	stmts, err := m.ParseStmts(code)
	if err != nil {
		panic(err)
	}
	return stmts
}

func (m *Machine) ParseDecls(code string) (decls []Decl, err error) {
	// Go only parses exprs and files,
	// so wrap in a func body.
	code = fmt.Sprintf("package repl\n%s\n", code)
	fn, err := m.ParseFile("<repl>", code)
	if err != nil {
		return nil, err
	}
	return fn.Decls, nil
}

func (m *Machine) MustParseDecls(code string) []Decl {
	decls, err := m.ParseDecls(code)
	if err != nil {
		panic(err)
	}
	return decls
}

// ParseFilePackageName returns the package name of a gno file.
func ParseFilePackageName(fname string) (string, error) {
	fs := token.NewFileSet()
	// Just parse the package clause, and nothing else.
	f, err := parser.ParseFile(fs, fname, nil, parser.PackageClauseOnly)
	if err != nil {
		return "", err
	}
	return f.Name.Name, nil
}

const (
	tokenCostFactor   = 1 // To be adjusted from benchmarks.
	nestingCostFactor = 1 // To be adjusted from benchmarks.
)

func newParserCallback(m *Machine) parser.ParserCallback {
	if m == nil || m.GasMeter == nil {
		return nil
	}
	return func(tok token.Token, nestLev int) {
		m.GasMeter.ConsumeGas(types.Gas(tokenCostFactor+nestLev*nestingCostFactor), "parsing")
	}
}

// ParseFile uses the Go parser to parse body. It then runs [Go2Gno] on the
// resulting AST -- the resulting FileNode is returned, together with any other
// error (including panics, which are recovered) from [Go2Gno].
func (m *Machine) ParseFile(fname string, body string) (fn *FileNode, err error) {
	return m.ParseFileVersion(fname, body, m.isInterrealmV3Context() || (strings.HasSuffix(fname, "_filetest.gno") && HasInterrealmV3Directive(body)))
}

// ParseFileVersion parses body with Interrealm v3 mut/scoped syntax enabled
// iff v3 (or EnableInterrealmV3Check) is true; otherwise it parses identically
// to Go/Gno 0.9 with mut and scoped treated as ordinary identifiers.
func (m *Machine) ParseFileVersion(fname string, body string, v3 bool) (fn *FileNode, err error) {
	// Use go parser to parse the body.
	fs := token.NewFileSet()
	// TODO(morgan): would be nice to add parser.SkipObjectResolution as we don't
	// seem to be using its features, but this breaks when testing (specifically redeclaration tests).
	const parseOpts = parser.ParseComments | parser.DeclarationErrors
	var (
		astf  *ast.File
		quals map[int]parser.TypeQual
	)
	if v3 || EnableInterrealmV3Check {
		var stripped []byte
		stripped, quals = parser.ScanTypeQualifiers([]byte(body))
		astf, err = parser.ParseFile2(fs, fname, stripped, parseOpts, newParserCallback(m))
	} else {
		astf, err = parser.ParseFile2(fs, fname, body, parseOpts, newParserCallback(m))
	}
	if err != nil {
		return nil, err
	}
	// Print the imports from the file's AST.
	// spew.Dump(f)

	// NOTE: DO NOT Disable this when running with -debug or similar.
	// Global environment variables are a vector for attack and should not
	// be relied upon for critical production systems.  Recovers from
	// Go2Gno and returns an error.
	// NOTE: Go2Gno is best implemented with panics due to inlined toXYZ() calls.
	defer func() {
		if r := recover(); r != nil {
			if rerr, ok := r.(error); ok {
				err = errors.Wrap(rerr, "parsing file")
			} else {
				err = errors.New(fmt.Sprintf("%v", r)).Stacktrace()
			}
			return
		}
	}()
	// Parse with Go2Gno.
	fn = go2gnoWithQuals(fs, astf, nil, quals).(*FileNode)
	fn.FileName = fname
	if v3 || EnableInterrealmV3Check {
		fn.SetAttribute(ATTR_INTERREALM_V3, true)
	}
	return fn, nil
}

// setSpan() will not attempt to overwrite an existing span.
// This usually happens when an inner node is passed outward,
// in which case we want to keep the original specificity.
func setSpan(fs *token.FileSet, gon ast.Node, n Node) Node {
	if n.GetSpan().IsZero() {
		n.SetSpan(SpanFromGo(fs, gon))
	}
	return n
}

// setSpanFromLeftChild bypasses the leftward Pos() recursion of
// Pos-recursive AST types (BinaryExpr, CallExpr, IndexExpr,
// SelectorExpr, SliceExpr, TypeAssertExpr — stdlib defines their
// Pos() as <leftField>.Pos()). Pos is taken from the already-
// translated leftmost child's Span; End from gon.End(), which is
// O(1) for these six types.
//
// CALLER must gate on `gon.<leftField>` being the same Go AST type
// as `gon` itself. This makes the induction
// `leftChild.GetSpan().Pos == fs.Position(gon.<leftField>.Pos())`
// hold. Weakening the gate to accept any Expr would break it: the
// *ast.ParenExpr case unwraps via `return toExpr(fs, gon.X)`, so a
// ParenExpr-wrapped leftmost child translates to a node whose Span
// starts at the *inner* expression — one column shy of the `(`.
func setSpanFromLeftChild(fs *token.FileSet, gon ast.Node, n Node, leftChild Node) {
	if fs == nil {
		return
	}
	endn := fs.Position(gon.End())
	n.SetSpan(Span{
		Pos: leftChild.GetSpan().Pos,
		End: Pos{Line: endn.Line, Column: endn.Column},
	})
}

// setSpanFromRightChild bypasses the rightward End() recursion of
// End-recursive AST types (StarExpr, UnaryExpr, ArrayType, MapType —
// stdlib defines their End() as <rightField>.End()). Pos is taken
// from gon.Pos() (O(1) for these four types: Star / OpPos / Lbrack /
// Map), End from the translated right child's Span.
//
// ChanType is also End-recursive in stdlib but is rejected at parse
// time by Go2Gno (panicWithPos("channels are not permitted")), so
// the chain cannot be constructed; no gate for it.
//
// CALLER must gate on the recursing field being the same Go AST type
// as `gon`.
func setSpanFromRightChild(fs *token.FileSet, gon ast.Node, n Node, rightChild Node) {
	if fs == nil {
		return
	}
	posn := fs.Position(gon.Pos())
	n.SetSpan(Span{
		Pos: Pos{Line: posn.Line, Column: posn.Column},
		End: rightChild.GetSpan().End,
	})
}

// If gon is a *ast.File, the name must be filled later.
//
// The deferred setSpan below acts as a default Span setter for every
// returned node — it short-circuits via IsZero when a case has
// already set the Span explicitly. Chain-recursive AST types
// (BinaryExpr, CallExpr, IndexExpr, SelectorExpr, SliceExpr,
// TypeAssertExpr, StarExpr, UnaryExpr, ArrayType, ChanType, MapType)
// must call setSpanFromLeftChild / setSpanFromRightChild inside their
// case to avoid SpanFromGo's O(N) gon.Pos()/gon.End() recursion;
// other cases let the defer handle it.
//
// fileComments carries the enclosing file's comment groups. It is consumed
// only at the FuncDecl boundary, to extract an Example test's "// Output:"
// directive (see exampleOutput); the *ast.File case supplies it from
// gon.Comments. All other recursive calls thread it through (or pass nil)
// without reading it.
//
// Callers must reject untrusted gon with checkCopies first; see maxCopiesPerByte.
type go2gnoState struct {
	fs             *token.FileSet
	quals          map[int]parser.TypeQual
	suppressOffset int
}

func (st *go2gnoState) qualAt(gon ast.Node) (parser.TypeQual, int) {
	if st == nil || len(st.quals) == 0 || st.fs == nil || gon == nil {
		return parser.TypeQualNone, -1
	}
	pos := gon.Pos()
	if !pos.IsValid() {
		return parser.TypeQualNone, -1
	}
	f := st.fs.File(pos)
	if f == nil {
		return parser.TypeQualNone, -1
	}
	off := f.Offset(pos)
	if off == st.suppressOffset {
		return parser.TypeQualNone, off
	}
	return st.quals[off], off
}

func isMutTypeExpr(x Expr) bool {
	switch cx := x.(type) {
	case *MutTypeExpr:
		return true
	case *StarExpr:
		return cx.isMut
	case *SliceTypeExpr:
		return cx.isMut
	case *MapTypeExpr:
		return cx.isMut
	case *InterfaceTypeExpr:
		return cx.isMut
	default:
		return false
	}
}

func Go2Gno(fs *token.FileSet, gon ast.Node, fileComments []*ast.CommentGroup) Node {
	return go2gnoWithQuals(fs, gon, fileComments, nil)
}

func go2gnoWithQuals(fs *token.FileSet, gon ast.Node, fileComments []*ast.CommentGroup, quals map[int]parser.TypeQual) Node {
	st := &go2gnoState{
		fs:             fs,
		quals:          quals,
		suppressOffset: -1,
	}
	return st.go2gno(gon, fileComments)
}

func (st *go2gnoState) go2gno(gon ast.Node, fileComments []*ast.CommentGroup) (n Node) {
	if gon == nil {
		return nil
	}
	fs := st.fs
	if fs != nil {
		defer func() {
			if n != nil {
				setSpan(fs, gon, n)
			}
		}()
	}

	// NOTE: gon.Pos() is O(depth) for the six Pos-recursive AST
	// types (BinaryExpr, CallExpr, IndexExpr, SelectorExpr,
	// SliceExpr, TypeAssertExpr); gon.End() is O(depth) for the five
	// End-recursive types (StarExpr, UnaryExpr, ArrayType, ChanType,
	// MapType) plus right-leaning BinaryExpr via Y. panicWithPos
	// below calls Pos() once on the outer gon — fine on the panic
	// path, but do not introduce per-node Pos()/End() walks without
	// considering the DoS implications.
	panicWithPos := func(fmtStr string, args ...any) {
		pos := fs.Position(gon.Pos())
		loc := fmt.Sprintf("%s:%d:%d", pos.Filename, pos.Line, pos.Column)
		panic(fmt.Errorf("%s: %v", loc, fmt.Sprintf(fmtStr, args...)))
	}

	switch gon := gon.(type) {
	case *ast.ParenExpr:
		return st.toExpr(gon.X)
	case *ast.Ident:
		nx := Nx(toName(gon))
		if q, _ := st.qualAt(gon); q == parser.TypeQualMut {
			if fs != nil {
				setSpan(fs, gon, nx)
			}
			return &MutTypeExpr{X: nx}
		}
		return nx
	case *ast.BasicLit:
		if gon == nil {
			return nil
		}
		return &BasicLitExpr{
			Kind:  toWord(gon.Kind),
			Value: gon.Value,
		}
	case *ast.BinaryExpr:
		bx := &BinaryExpr{
			Left:  st.toExpr(gon.X),
			Op:    toWord(gon.Op),
			Right: st.toExpr(gon.Y),
		}
		// Two gates because BinaryExpr is the only AST type with
		// both Pos- and End-recursion (Pos = X.Pos, End = Y.End).
		// Left gate fires on left-leaning chains like `1 + 1 + 1`
		// (the adversarial DoS shape). Right gate covers precedence-
		// chained shapes like `1 + 2*3*4` where gon.Y is itself a
		// BinaryExpr — bounded by Go's 5 precedence tiers, so not a
		// DoS surface, but the gate keeps the pattern symmetric.
		if _, chained := gon.X.(*ast.BinaryExpr); chained {
			setSpanFromLeftChild(fs, gon, bx, bx.Left)
		} else if _, chained := gon.Y.(*ast.BinaryExpr); chained {
			setSpanFromRightChild(fs, gon, bx, bx.Right)
		}
		return bx
	case *ast.CallExpr:
		cx := &CallExpr{
			Func: st.toExpr(gon.Fun),
			Args: st.toExprs(gon.Args),
			Varg: gon.Ellipsis.IsValid(),
		}
		if _, chained := gon.Fun.(*ast.CallExpr); chained {
			setSpanFromLeftChild(fs, gon, cx, cx.Func)
		}
		return cx
	case *ast.IndexExpr:
		ix := &IndexExpr{
			X:     st.toExpr(gon.X),
			Index: st.toExpr(gon.Index),
		}
		if _, chained := gon.X.(*ast.IndexExpr); chained {
			setSpanFromLeftChild(fs, gon, ix, ix.X)
		}
		return ix
	case *ast.SelectorExpr:
		// Only `mut pkg.T` qualifies the selector; in `mut I(x).M()` or
		// `mut T{...}.M()` the qualifier belongs to the operand.
		q, off := parser.TypeQualNone, -1
		if parser.QualBindsSelector(gon) {
			q, off = st.qualAt(gon)
		}
		prevSuppress := st.suppressOffset
		if q == parser.TypeQualMut {
			st.suppressOffset = off
		}
		xExpr := st.toExpr(gon.X)
		st.suppressOffset = prevSuppress
		sx := &SelectorExpr{
			X:   xExpr,
			Sel: toName(gon.Sel),
		}
		if _, chained := gon.X.(*ast.SelectorExpr); chained {
			setSpanFromLeftChild(fs, gon, sx, sx.X)
		}
		if q == parser.TypeQualMut {
			if fs != nil {
				setSpan(fs, gon, sx)
			}
			return &MutTypeExpr{X: sx}
		}
		return sx
	case *ast.SliceExpr:
		sx := &SliceExpr{
			X:    st.toExpr(gon.X),
			Low:  st.toExpr(gon.Low),
			High: st.toExpr(gon.High),
			Max:  st.toExpr(gon.Max),
		}
		if _, chained := gon.X.(*ast.SliceExpr); chained {
			setSpanFromLeftChild(fs, gon, sx, sx.X)
		}
		return sx
	case *ast.StarExpr:
		sx := &StarExpr{
			X: st.toExpr(gon.X),
		}
		if q, _ := st.qualAt(gon); q == parser.TypeQualMut {
			sx.isMut = true
		}
		if _, chained := gon.X.(*ast.StarExpr); chained {
			setSpanFromRightChild(fs, gon, sx, sx.X)
		}
		return sx
	case *ast.TypeAssertExpr:
		typeExpr := st.toExpr(gon.Type)
		tx := &TypeAssertExpr{
			X:     st.toExpr(gon.X),
			Type:  typeExpr,
			isMut: isMutTypeExpr(typeExpr),
		}
		if _, chained := gon.X.(*ast.TypeAssertExpr); chained {
			setSpanFromLeftChild(fs, gon, tx, tx.X)
		}
		return tx
	case *ast.UnaryExpr:
		if gon.Op == token.TILDE {
			panicWithPos("tilde operator is not permitted")
		}
		if gon.Op == token.AND {
			rx := &RefExpr{
				X: st.toExpr(gon.X),
			}
			if _, chained := gon.X.(*ast.UnaryExpr); chained {
				setSpanFromRightChild(fs, gon, rx, rx.X)
			}
			return rx
		}
		ux := &UnaryExpr{
			X:  st.toExpr(gon.X),
			Op: toWord(gon.Op),
		}
		if _, chained := gon.X.(*ast.UnaryExpr); chained {
			setSpanFromRightChild(fs, gon, ux, ux.X)
		}
		return ux
	case *ast.CompositeLit:
		// If ArrayType with ellipsis for length,
		// just figure out the length here.
		return &CompositeLitExpr{
			Type: st.toExpr(gon.Type),
			Elts: st.toKeyValueExprs(gon.Elts),
		}
	case *ast.KeyValueExpr:
		return &KeyValueExpr{
			Key:   st.toExpr(gon.Key),
			Value: st.toExpr(gon.Value),
		}
	case *ast.FuncLit:
		type_ := st.go2gno(gon.Type, fileComments).(*FuncTypeExpr)

		return &FuncLitExpr{
			Type: *type_,
			Body: st.toBody(gon.Body),
		}
	case *ast.Field:
		if len(gon.Names) == 0 {
			return &FieldTypeExpr{
				NameExpr: *Nx(""),
				Type:     st.toExpr(gon.Type),
				Tag:      st.toExpr(gon.Tag),
			}
		} else if len(gon.Names) == 1 {
			return &FieldTypeExpr{
				NameExpr: *Nx(toName(gon.Names[0])),
				Type:     st.toExpr(gon.Type),
				Tag:      st.toExpr(gon.Tag),
			}
		} else {
			panicWithPos(
				"expected a Go Field with 1 name but got %v.\n"+
					"maybe call toFields",
				gon.Names)
		}
	case *ast.ArrayType:
		_, chained := gon.Elt.(*ast.ArrayType)
		if _, ok := gon.Len.(*ast.Ellipsis); ok {
			ax := &ArrayTypeExpr{
				Len: nil,
				Elt: st.toExpr(gon.Elt),
			}
			if chained {
				setSpanFromRightChild(fs, gon, ax, ax.Elt)
			}
			return ax
		} else if gon.Len == nil {
			sx := &SliceTypeExpr{
				Elt: st.toExpr(gon.Elt),
				Vrd: false,
			}
			if q, _ := st.qualAt(gon); q == parser.TypeQualMut {
				sx.isMut = true
			}
			if chained {
				setSpanFromRightChild(fs, gon, sx, sx.Elt)
			}
			return sx
		}
		ax := &ArrayTypeExpr{
			Len: st.toExpr(gon.Len),
			Elt: st.toExpr(gon.Elt),
		}
		if chained {
			setSpanFromRightChild(fs, gon, ax, ax.Elt)
		}
		return ax
	case *ast.Ellipsis:
		sx := &SliceTypeExpr{
			Elt: st.toExpr(gon.Elt),
			Vrd: true,
		}
		if q, _ := st.qualAt(gon); q == parser.TypeQualMut {
			sx.isMut = true
		}
		return sx
	case *ast.InterfaceType:
		var methods []FieldTypeExpr
		if gon.Methods != nil && len(gon.Methods.List) > 0 {
			methods = make([]FieldTypeExpr, 0, len(gon.Methods.List))
			for _, f := range gon.Methods.List {
				if len(f.Names) == 0 {
					for cur := f.Type; cur != nil; {
						if q, _ := st.qualAt(cur); q == parser.TypeQualMut {
							panicWithPos("gno 0.10: embedded interface in interface type cannot be marked mut (mark mut on methods or on the interface value)")
						}
						if pe, ok := cur.(*ast.ParenExpr); ok {
							cur = pe.X
						} else {
							break
						}
					}
					ftx := FieldTypeExpr{
						NameExpr: *Nx(""),
						Type:     st.toExpr(f.Type),
						Tag:      st.toExpr(f.Tag),
					}
					setSpan(st.fs, f, &ftx)
					methods = append(methods, ftx)
				} else {
					for _, n := range f.Names {
						var mutRecv IfaceMethodMode
						if q, _ := st.qualAt(n); q == parser.TypeQualMut {
							mutRecv = IfaceMethodMut
						}
						ftx := FieldTypeExpr{
							NameExpr: *Nx(toName(n)),
							Type:     st.toExpr(f.Type),
							Tag:      st.toExpr(f.Tag),
							mutRecv:  mutRecv,
						}
						setSpan(st.fs, f, &ftx)
						methods = append(methods, ftx)
					}
				}
			}
		}
		ix := &InterfaceTypeExpr{
			Methods: methods,
		}
		if q, _ := st.qualAt(gon); q == parser.TypeQualMut {
			ix.isMut = true
		}
		return ix
	case *ast.ChanType:
		panicWithPos("channels are not permitted")
	case *ast.FuncType:
		fx := &FuncTypeExpr{
			Params:  st.toFieldsFromList(gon.Params),
			Results: st.toFieldsFromList(gon.Results),
		}
		switch q, _ := st.qualAt(gon); q {
		case parser.TypeQualScoped:
			fx.isScoped = true
		case parser.TypeQualMut:
			fx.isMut = true
		}
		return fx
	case *ast.MapType:
		mx := &MapTypeExpr{
			Key:   st.toExpr(gon.Key),
			Value: st.toExpr(gon.Value),
		}
		if q, _ := st.qualAt(gon); q == parser.TypeQualMut {
			mx.isMut = true
		}
		if _, chained := gon.Value.(*ast.MapType); chained {
			setSpanFromRightChild(fs, gon, mx, mx.Value)
		}
		return mx
	case *ast.StructType:
		return &StructTypeExpr{
			Fields: st.toFieldsFromList(gon.Fields),
		}
	case *ast.AssignStmt:
		return &AssignStmt{
			Lhs: st.toExprs(gon.Lhs),
			Op:  toWord(gon.Tok),
			Rhs: st.toExprs(gon.Rhs),
		}
	case *ast.BlockStmt:
		return &BlockStmt{
			Body: st.toBody(gon),
		}
	case *ast.BranchStmt:
		return &BranchStmt{
			Op:    toWord(gon.Tok),
			Label: toName(gon.Label),
		}
	case *ast.DeclStmt:
		return &DeclStmt{
			Body: st.toSimpleDeclStmts(gon.Decl.(*ast.GenDecl)),
		}
	case *ast.DeferStmt:
		cx := st.toExpr(gon.Call).(*CallExpr)
		return &DeferStmt{
			Call: *cx,
		}
	case *ast.ExprStmt:
		return &ExprStmt{
			X: st.toExpr(gon.X),
		}
	case *ast.ForStmt:
		return &ForStmt{
			Init: st.toSimp(gon.Init),
			Cond: st.toExpr(gon.Cond),
			Post: st.toSimp(gon.Post),
			Body: st.toBody(gon.Body),
		}
	case *ast.IfStmt:
		thenStmt := IfCaseStmt{
			Body: st.toBody(gon.Body),
		}
		setSpan(fs, gon.Body, &thenStmt)
		ess := []Stmt(nil)
		if gon.Else != nil {
			if _, ok := gon.Else.(*ast.BlockStmt); ok {
				ess = st.go2gno(gon.Else, fileComments).(*BlockStmt).Body
			} else {
				ess = []Stmt{st.toStmt(gon.Else)}
			}
		}
		elseStmt := IfCaseStmt{
			Body: ess,
		}
		if gon.Else != nil {
			setSpan(fs, gon.Else, &elseStmt)
		}
		return &IfStmt{
			Init: st.toSimp(gon.Init),
			Cond: st.toExpr(gon.Cond),
			Then: thenStmt,
			Else: elseStmt,
		}
	case *ast.IncDecStmt:
		return &IncDecStmt{
			X:  st.toExpr(gon.X),
			Op: toWord(gon.Tok),
		}
	case *ast.LabeledStmt:
		stmt := st.toStmt(gon.Stmt)
		stmt.SetLabel(toName(gon.Label))
		return stmt
	case *ast.RangeStmt:
		return &RangeStmt{
			X:     st.toExpr(gon.X),
			Key:   st.toExpr(gon.Key),
			Value: st.toExpr(gon.Value),
			Op:    toWord(gon.Tok),
			Body:  st.toBody(gon.Body),
		}
	case *ast.ReturnStmt:
		return &ReturnStmt{
			Results: st.toExprs(gon.Results),
		}
	case *ast.TypeSwitchStmt:
		switch as := gon.Assign.(type) {
		case *ast.AssignStmt:
			// A blank type switch variable gets no slot, which the
			// preprocessor and doOpTypeSwitch both assume it has. Go's
			// parser rejects it while resolving declarations, which
			// ParseFile asks for, so this only fires on the ParseExpr and
			// ParseStmts paths.
			if as.Lhs[0].(*ast.Ident).Name == blankIdentifier {
				panicWithPos("no new variables on left side of :=")
			}
			return &SwitchStmt{
				Init:         st.toStmt(gon.Init),
				X:            st.toExpr(as.Rhs[0].(*ast.TypeAssertExpr).X),
				IsTypeSwitch: true,
				Clauses:      st.toClauses(gon.Body.List),
				VarName:      toName(as.Lhs[0].(*ast.Ident)),
			}
		case *ast.ExprStmt:
			return &SwitchStmt{
				Init:         st.toStmt(gon.Init),
				X:            st.toExpr(as.X.(*ast.TypeAssertExpr).X),
				IsTypeSwitch: true,
				Clauses:      st.toClauses(gon.Body.List),
				VarName:      "",
			}
		default:
			panicWithPos("unexpected *ast.TypeSwitchStmt.Assign type %s",
				reflect.TypeOf(gon.Assign).String())
		}
	case *ast.SwitchStmt:
		x := st.toExpr(gon.Tag)
		if x == nil {
			// if tag is nil, default to "true"
			x = Nx(Name("true"))
		}
		return &SwitchStmt{
			Init:         st.toStmt(gon.Init),
			X:            x,
			IsTypeSwitch: false,
			Clauses:      st.toClauses(gon.Body.List),
		}
	case *ast.FuncDecl:
		isMethod := gon.Recv != nil
		recv := FieldTypeExpr{}
		if isMethod {
			if len(gon.Recv.List) > 1 {
				panicWithPos("method has multiple receivers")
			}
			if len(gon.Recv.List) == 0 {
				panicWithPos("method has no receiver")
			}
			recv = *st.go2gno(gon.Recv.List[0], fileComments).(*FieldTypeExpr)
		}
		name := toName(gon.Name)
		type_ := st.go2gno(gon.Type, fileComments).(*FuncTypeExpr)
		var body []Stmt
		if gon.Body != nil {
			body = st.go2gno(gon.Body, fileComments).(*BlockStmt).Body
		}
		fd := &FuncDecl{
			IsMethod: isMethod,
			Recv:     recv,
			NameExpr: NameExpr{Name: name},
			Type:     *type_,
			Body:     body,
		}
		if gon.Body != nil && strings.HasPrefix(gon.Name.Name, "Example") && fileComments != nil {
			output, unordered, hasOutput := exampleOutput(gon.Body, fileComments)
			if hasOutput {
				fd.SetAttribute(ATTR_EXAMPLE_OUTPUT, output)
				fd.SetAttribute(ATTR_OUTPUT_UNORDERED, unordered)
			}
		}
		return fd
	case *ast.GenDecl:
		panicWithPos("unexpected *ast.GenDecl; use toDecls(fs,) instead")
	case *ast.File:
		pkgName := Name(gon.Name.Name)
		decls := make([]Decl, 0, len(gon.Decls))
		for _, d := range gon.Decls {
			if gd, ok := d.(*ast.GenDecl); ok {
				decls = append(decls, st.toDecls(gd)...)
			} else {
				decls = append(decls, st.toDecl(d, gon.Comments))
			}
		}
		return &FileNode{
			FileName: "", // filled later.
			PkgName:  pkgName,
			Decls:    decls,
		}
	case *ast.EmptyStmt:
		return &EmptyStmt{}
	case *ast.IndexListExpr:
		if len(gon.Indices) > 1 {
			panicWithPos("invalid operation: more than one index")
		}
		panicWithPos("invalid operation: indexList is not permitted in Gno")
	case *ast.GoStmt:
		panicWithPos("goroutines are not permitted")
	case *ast.SendStmt:
		panicWithPos("send statements are not permitted")
	case *ast.SelectStmt:
		panicWithPos("select statements are not permitted")
	default:
		panicWithPos("unknown Go type %v: %s\n",
			reflect.TypeOf(gon),
			spew.Sdump(gon),
		)
	}

	return
}

//----------------------------------------
// utility methods

func toName(name *ast.Ident) Name {
	if name == nil {
		return Name("")
	} else {
		return Name(name.Name)
	}
}

var token2word = map[token.Token]Word{
	token.ILLEGAL:        ILLEGAL,
	token.IDENT:          NAME,
	token.INT:            INT,
	token.FLOAT:          FLOAT,
	token.IMAG:           IMAG,
	token.CHAR:           CHAR,
	token.STRING:         STRING,
	token.ADD:            ADD,
	token.SUB:            SUB,
	token.MUL:            MUL,
	token.QUO:            QUO,
	token.REM:            REM,
	token.AND:            BAND,
	token.OR:             BOR,
	token.XOR:            XOR,
	token.SHL:            SHL,
	token.SHR:            SHR,
	token.AND_NOT:        BAND_NOT,
	token.ADD_ASSIGN:     ADD_ASSIGN,
	token.SUB_ASSIGN:     SUB_ASSIGN,
	token.MUL_ASSIGN:     MUL_ASSIGN,
	token.QUO_ASSIGN:     QUO_ASSIGN,
	token.REM_ASSIGN:     REM_ASSIGN,
	token.AND_ASSIGN:     BAND_ASSIGN,
	token.OR_ASSIGN:      BOR_ASSIGN,
	token.XOR_ASSIGN:     XOR_ASSIGN,
	token.SHL_ASSIGN:     SHL_ASSIGN,
	token.SHR_ASSIGN:     SHR_ASSIGN,
	token.AND_NOT_ASSIGN: BAND_NOT_ASSIGN,
	token.LAND:           LAND,
	token.LOR:            LOR,
	token.ARROW:          ARROW,
	token.INC:            INC,
	token.DEC:            DEC,
	token.EQL:            EQL,
	token.LSS:            LSS,
	token.GTR:            GTR,
	token.ASSIGN:         ASSIGN,
	token.NOT:            NOT,
	token.NEQ:            NEQ,
	token.LEQ:            LEQ,
	token.GEQ:            GEQ,
	token.DEFINE:         DEFINE,
	token.BREAK:          BREAK,
	token.CASE:           CASE,
	token.CHAN:           CHAN,
	token.CONST:          CONST,
	token.CONTINUE:       CONTINUE,
	token.DEFAULT:        DEFAULT,
	token.DEFER:          DEFER,
	token.ELSE:           ELSE,
	token.FALLTHROUGH:    FALLTHROUGH,
	token.FOR:            FOR,
	token.FUNC:           FUNC,
	token.GO:             GO,
	token.GOTO:           GOTO,
	token.IF:             IF,
	token.IMPORT:         IMPORT,
	token.RETURN:         RETURN,
	token.SELECT:         SELECT,
	token.STRUCT:         STRUCT,
	token.TYPE:           TYPE,
	token.VAR:            VAR,
}

func toWord(tok token.Token) Word {
	return token2word[tok]
}

func (st *go2gnoState) toExpr(gox ast.Expr) Expr {
	// TODO: could the language handle this?
	gnox := st.go2gno(gox, nil)
	if gnox == nil {
		return nil
	} else {
		return gnox.(Expr)
	}
}

func (st *go2gnoState) toExprs(goxs []ast.Expr) (gnoxs Exprs) {
	if len(goxs) == 0 {
		return nil
	}
	gnoxs = make([]Expr, len(goxs))
	for i, x := range goxs {
		gnoxs[i] = st.toExpr(x)
	}
	return
}

func (st *go2gnoState) toStmt(gos ast.Stmt) Stmt {
	gnos := st.go2gno(gos, nil)
	if gnos == nil {
		return nil
	} else {
		return gnos.(Stmt)
	}
}

func (st *go2gnoState) toStmts(goss []ast.Stmt) (gnoss Body) {
	gnoss = make([]Stmt, len(goss))
	for i, x := range goss {
		gnoss[i] = st.toStmt(x)
	}
	return
}

func (st *go2gnoState) toBody(body *ast.BlockStmt) Body {
	if body == nil {
		return nil
	}
	return st.toStmts(body.List)
}

func (st *go2gnoState) toSimp(gos ast.Stmt) Stmt {
	gnos := st.go2gno(gos, nil)
	if gnos == nil {
		return nil
	} else {
		return gnos.(SimpleStmt).(Stmt)
	}
}

func (st *go2gnoState) toDecl(god ast.Decl, fileComments []*ast.CommentGroup) Decl {
	gnod := st.go2gno(god, fileComments)
	if gnod == nil {
		return nil
	} else {
		return gnod.(Decl)
	}
}

func (st *go2gnoState) toDecls(gd *ast.GenDecl) (ds Decls) {
	fs := st.fs
	ds = make([]Decl, 0, len(gd.Specs))
	/*
		Within a parenthesized const declaration list the
		expression list may be omitted from any but the
		first ConstSpec. Such an empty list is equivalent
		to the textual substitution of the first preceding
		non-empty expression list and its type if any.
	*/
	var lastValues Exprs       // (see Go iota spec above)
	var lastType Expr          // (see Go iota spec above)
	var lastValueHasBlock bool // see the function literal check below
	for si, s := range gd.Specs {
		switch s := s.(type) {
		case *ast.TypeSpec:
			name := toName(s.Name)
			tipe := st.toExpr(s.Type)
			alias := s.Assign != 0
			td := &TypeDecl{
				NameExpr: NameExpr{Name: name},
				Type:     tipe,
				IsAlias:  alias,
			}
			setSpan(fs, s, td)
			ds = append(ds, td)
		case *ast.ValueSpec:
			if gd.Tok == token.CONST {
				var names []NameExpr
				var tipe Expr
				var values Exprs
				for _, id := range s.Names {
					names = append(names, *Nx(toName(id)))
				}

				// Inherit the last type when
				// both type and value are nil
				if s.Type == nil && s.Values == nil {
					tipe = lastType
				} else {
					tipe = st.toExpr(s.Type)
					lastType = tipe
				}

				if s.Values == nil {
					// Does not work unless len(s.Names) == len(lastValues)
					if len(s.Names) != len(lastValues) {
						lastValues = nil
						lastValueHasBlock = false
					}
					// A function literal is the only way to put block nodes,
					// each several times larger than any expression node, into
					// a constant expression, and checkCopies counts nodes, not
					// bytes. go/types already rejects one in a const, so this
					// only fires on the ParseExpr and ParseStmts paths.
					if lastValueHasBlock {
						panic("const declaration inheritance of a function literal is not supported; repeat the expression explicitly")
					}
					values = copyExprs(lastValues)
				} else {
					values = st.toExprs(s.Values)
					lastValues = values
					lastValueHasBlock = false
					for _, value := range values {
						Transcribe(value, func(_ []Node, _ TransField, _ int, n Node, stage TransStage) (Node, TransCtrl) {
							if _, ok := n.(BlockNode); ok && stage == TRANS_ENTER {
								lastValueHasBlock = true
							}
							return n, TRANS_CONTINUE
						})
					}
				}
				cd := &ValueDecl{
					NameExprs: names,
					Type:      tipe,
					Values:    values,
					Const:     true,
				}
				cd.SetAttribute(ATTR_IOTA, si)
				setSpan(fs, s, cd)
				ds = append(ds, cd)
			} else {
				var names []NameExpr
				var tipe Expr
				var values Exprs
				for _, id := range s.Names {
					names = append(names, *Nx(toName(id)))
				}
				tipe = st.toExpr(s.Type)
				if s.Values != nil {
					values = st.toExprs(s.Values)
				}
				vd := &ValueDecl{
					NameExprs: names,
					Type:      tipe,
					Values:    values,
					Const:     false,
				}
				setSpan(fs, s, vd)
				ds = append(ds, vd)
			}
		case *ast.ImportSpec:
			path, err := strconv.Unquote(s.Path.Value)
			if err != nil {
				panic("unexpected import spec path type")
			}
			im := &ImportDecl{
				NameExpr: *Nx(toName(s.Name)),
				PkgPath:  path,
			}
			setSpan(fs, s, im)
			ds = append(ds, im)
		default:
			panic(fmt.Sprintf(
				"unexpected decl spec %v",
				reflect.TypeOf(s)))
		}
	}

	return ds
}

func (st *go2gnoState) toSimpleDeclStmts(gd *ast.GenDecl) (sds []Stmt) {
	ds := st.toDecls(gd)
	sds = make([]Stmt, len(ds))
	for i, d := range ds {
		sds[i] = d.(SimpleDeclStmt).(Stmt)
	}
	return
}

func (st *go2gnoState) toFieldsFromList(fl *ast.FieldList) (ftxs []FieldTypeExpr) {
	if fl == nil {
		return nil
	} else {
		ftxs = st.toFields(fl.List...)
		return
	}
}

func (st *go2gnoState) toFields(fields ...*ast.Field) (ftxs []FieldTypeExpr) {
	fs := st.fs
	if len(fields) == 0 {
		return nil
	}
	ftxs = make([]FieldTypeExpr, 0, len(fields)) // may grow longer
	for _, f := range fields {
		if len(f.Names) == 0 {
			// a single unnamed field w/ type
			ftx := FieldTypeExpr{
				NameExpr: *Nx(""),
				Type:     st.toExpr(f.Type),
				Tag:      st.toExpr(f.Tag),
			}
			setSpan(fs, f, &ftx)
			ftxs = append(ftxs, ftx)
		} else {
			// one or more named fields
			for _, n := range f.Names {
				ftx := FieldTypeExpr{
					NameExpr: *Nx(toName(n)),
					Type:     st.toExpr(f.Type),
					Tag:      st.toExpr(f.Tag),
				}
				setSpan(fs, f, &ftx)
				ftxs = append(ftxs, ftx)
			}
		}
	}
	return
}

// maxCopiesPerByte bounds how many nodes Go2Gno may add per source byte by
// copying a subtree: toFields gives every name in `a, b T` its own T, and
// toDecls gives every bare const spec its own copy of the last type and values.
// Copies nest and multiply. The bound scales with the source, so splitting it
// across files or queries does not raise it.
const maxCopiesPerByte = 1

func checkCopies(n ast.Node, srcLen int) error {
	limit := srcLen * maxCopiesPerByte
	if _, added := copiedNodes(n, limit); added > limit {
		// The keeper prints only a tm2 error's message, not a fmt.Errorf one.
		return errors.New(fmt.Sprintf("declarations copy more than %d nodes for %d source bytes", limit, srcLen))
	}
	return nil
}

// copiedNodes returns the node count of n and how many nodes Go2Gno adds to it
// by copying, with added capped just above limit. The go/ast holds a single
// copy of each subtree, so the walk is linear.
func copiedNodes(n ast.Node, limit int) (size, added int) {
	ast.Inspect(n, func(c ast.Node) bool {
		switch c := c.(type) {
		case nil, *ast.CommentGroup:
			return false
		case *ast.Field:
			typeSize, typeAdded := copiedNodes(c.Type, limit)
			tag := 0
			if c.Tag != nil {
				tag = 1
			}
			// toFields emits a FieldTypeExpr, name, type and tag per name, and
			// an empty name for an unnamed field.
			fieldSize := 1 + len(c.Names) + typeSize + tag
			converted := max(len(c.Names), 1) * (2 + typeSize + typeAdded + tag)
			size += fieldSize
			added = min(added+converted-fieldSize, limit+1)
			return false
		case *ast.GenDecl:
			if c.Tok == token.CONST {
				declSize, declAdded := constCopies(c, limit)
				size += declSize
				added = min(added+declAdded, limit+1)
				return false
			}
		}
		size++
		return added <= limit
	})
	return size, added
}

// constCopies mirrors toDecls, which copies the last type and values into
// every spec that omits both.
func constCopies(d *ast.GenDecl, limit int) (size, added int) {
	size = 1
	var lastType, lastValues, lastLen int
	for _, s := range d.Specs {
		s := s.(*ast.ValueSpec)
		size += 1 + len(s.Names)
		if s.Type == nil && s.Values == nil {
			added += lastType
		} else {
			typeSize, typeAdded := copiedNodes(s.Type, limit)
			size += typeSize
			added += typeAdded
			lastType = typeSize + typeAdded
		}
		if s.Values != nil {
			lastLen, lastValues = len(s.Values), 0
			for _, v := range s.Values {
				valueSize, valueAdded := copiedNodes(v, limit)
				size += valueSize
				added += valueAdded
				lastValues += valueSize + valueAdded
			}
		} else if len(s.Names) == lastLen {
			added += lastValues
		} else {
			lastLen = 0 // toDecls drops the values for good
		}
		added = min(added, limit+1)
	}
	return size, added
}

func (st *go2gnoState) toKeyValueExprs(elts []ast.Expr) (kvxs KeyValueExprs) {
	fs := st.fs
	kvxs = make([]KeyValueExpr, len(elts))
	for i, x := range elts {
		if kvx, ok := x.(*ast.KeyValueExpr); ok {
			kvxs[i] = *st.go2gno(kvx, nil).(*KeyValueExpr)
		} else {
			kvx := KeyValueExpr{
				Key:   nil,
				Value: st.toExpr(x),
			}
			setSpan(fs, x, &kvx)
			kvxs[i] = kvx
		}
	}
	return
}

// Preserves textual clause order. Source order matters for `fallthrough`,
// which jumps to the next textual clause regardless of whether it is a
// default clause. The default's "match only when no case matched" semantics
// are handled at evaluation time in doOpSwitchClause / doOpTypeSwitch.
func (st *go2gnoState) toClauses(csz []ast.Stmt) []SwitchClauseStmt {
	res := make([]SwitchClauseStmt, 0, len(csz))
	sawDefault := false
	for _, cs := range csz {
		clause := st.toSwitchClauseStmt(cs.(*ast.CaseClause))
		if len(clause.Cases) == 0 {
			if sawDefault {
				panic("duplicate default clause")
			}
			sawDefault = true
		}
		res = append(res, clause)
	}
	return res
}

func (st *go2gnoState) toSwitchClauseStmt(cc *ast.CaseClause) SwitchClauseStmt {
	scs := SwitchClauseStmt{
		Cases: st.toExprs(cc.List),
		Body:  st.toStmts(cc.Body),
	}
	setSpan(st.fs, cc, &scs)
	return scs
}
