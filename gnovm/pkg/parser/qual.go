package parser

import (
	"bytes"
	"go/ast"
	goparser "go/parser"
	"go/scanner"
	"go/token"
	"sort"
	"strings"

	"golang.org/x/tools/go/ast/astutil"
)

// TypeQual identifies a Gno Interrealm v3 type qualifier immediately preceding
// a type expression in source code.
type TypeQual uint8

const (
	TypeQualNone TypeQual = iota
	// TypeQualMut marks a mutable reference/interface type (`mut *T`, `mut []T`,
	// `mut ...T`, `mut map[K]V`, `mut any`, `mut I`, `mut pkg.I`, `mut interface{...}`)
	// or a func that changes its own state (`mut func() int`).
	TypeQualMut
	// TypeQualScoped marks a non-escaping function type (`scoped func(...)`).
	TypeQualScoped
)

// IsTypeQualifierWord reports a word ScanTypeQualifiers may read as a
// qualifier; in a gno 0.10 package it names nothing.
func IsTypeQualifierWord(word string) bool { return word == "mut" || word == "scoped" }

type scannedTok struct {
	pos int
	tok token.Token
	lit string
}

// ScanTypeQualifiers scans Go/Gno source bytes and strips Interrealm v3 type
// qualifiers (`mut` and `scoped`) in-place by replacing them with equal-length
// ASCII spaces so that every remaining token keeps its exact byte offset, line,
// and column.
//
// It returns:
//   - stripped: source bytes with `mut`/`scoped` qualifiers blanked to spaces
//     (returns src unchanged without allocating when no qualifiers are present).
//   - quals: map from the byte offset of the qualified type's starting token
//     (e.g. `*`, `[`, `...`, `map`, `interface`, `func`, or identifier) to its TypeQual.
func ScanTypeQualifiers(src []byte) (stripped []byte, quals map[int]TypeQual) {
	// Fast path: check if "mut" or "scoped" appears anywhere in src before
	// running go/scanner.
	if !containsQualBytes(src) {
		return src, nil
	}

	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))

	var s scanner.Scanner
	s.Init(file, src, nil, 0) // skip comments

	var toks []scannedTok
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		toks = append(toks, scannedTok{
			pos: file.Offset(pos),
			tok: tok,
			lit: lit,
		})
	}

	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.tok != token.IDENT {
			continue
		}
		var prevTok token.Token
		if i > 0 {
			prevTok = toks[i-1].tok
		}

		switch t.lit {
		case "scoped":
			// `scoped func(...)` in type position.
			// Never trigger after `var`, `const`, `type`, `func`, `package`, or `.`
			// (e.g. `var scoped func()`, `x.scoped`).
			if i+1 < len(toks) && toks[i+1].tok == token.FUNC && !isDeclOrSelectPrev(prevTok) {
				stripped = ensureCopy(stripped, src)
				blankBytes(stripped, t.pos, len("scoped"))
				if quals == nil {
					quals = make(map[int]TypeQual)
				}
				quals[toks[i+1].pos] = TypeQualScoped
			}

		case "mut":
			if isDeclOrSelectPrev(prevTok) || i+1 >= len(toks) {
				continue
			}
			next := toks[i+1]
			isQual := false
			switch next.tok {
			case token.MUL, token.ELLIPSIS:
				// `mut *T` or `mut ...T`: the next token must start a type, so
				// neither `mut * 2` nor a spread `f(mut...)` is taken for a qualifier.
				if i+2 < len(toks) && canStartType(toks[i+2].tok) {
					isQual = true
				}
			case token.LBRACK:
				// `mut []T` — only slice types (empty brackets `[]`), never indexing `mut[i]`.
				if i+2 < len(toks) && toks[i+2].tok == token.RBRACK {
					isQual = true
				}
			case token.MAP, token.INTERFACE:
				// `mut map[K]V` or `mut interface{...}`.
				isQual = true
			case token.FUNC:
				// `mut func(...)`, a type or a literal.
				isQual = true
			case token.IDENT:
				// `mut any`, `mut I`, `mut pkg.I`, `mut NamedType`.
				// Two adjacent identifiers are never valid in a Go expression;
				// exclude `mut` when it's a var/const/type/func/package name
				// (handled by isDeclOrSelectPrev above).
				isQual = true
			}
			if isQual {
				stripped = ensureCopy(stripped, src)
				blankBytes(stripped, t.pos, len("mut"))
				if quals == nil {
					quals = make(map[int]TypeQual)
				}
				quals[next.pos] = TypeQualMut
			}
		}
	}

	if stripped == nil {
		return src, nil
	}
	return stripped, quals
}

// StripTypeQualifiers returns Go-parseable source with Interrealm v3 `mut` and
// `scoped` type qualifiers replaced by equal-length spaces, preserving all
// line/column/byte positions.
func StripTypeQualifiers(src []byte) []byte {
	stripped, _ := ScanTypeQualifiers(src)
	return stripped
}

func isDeclOrSelectPrev(tok token.Token) bool {
	switch tok {
	case token.VAR, token.CONST, token.TYPE, token.FUNC, token.PACKAGE, token.PERIOD:
		return true
	}
	return false
}

func canStartType(tok token.Token) bool {
	switch tok {
	case token.IDENT, token.MUL, token.LBRACK, token.MAP, token.STRUCT,
		token.INTERFACE, token.FUNC, token.LPAREN, token.CHAN, token.ARROW:
		return true
	}
	return false
}

func ensureCopy(dst, src []byte) []byte {
	if dst != nil {
		return dst
	}
	cp := make([]byte, len(src))
	copy(cp, src)
	return cp
}

func blankBytes(buf []byte, offset, n int) {
	for i := 0; i < n && offset+i < len(buf); i++ {
		buf[offset+i] = ' '
	}
}

// containsQualBytes is a fast byte scan for "mut" or "scoped" before invoking
// go/scanner. False positives (e.g. "immutable" or inside comments) are
// filtered accurately by the scanner pass.
func containsQualBytes(src []byte) bool {
	for i := 0; i+3 <= len(src); i++ {
		if src[i] == 'm' && src[i+1] == 'u' && src[i+2] == 't' {
			return true
		}
		if src[i] == 's' && i+6 <= len(src) &&
			src[i+1] == 'c' && src[i+2] == 'o' && src[i+3] == 'p' &&
			src[i+4] == 'e' && src[i+5] == 'd' {
			return true
		}
	}
	return false
}

// Names that wrap a qualified type while go/format runs: `mut *T` becomes
// `ᵍᵐ[*T]`, an index expression the printer keeps in place, `mut ...T`
// becomes `...ᵍᵛ[T]`, and an interface method `mut Write(...)` becomes
// `ᵍᵐᵗ_Write(...)`. Each wrap is as wide as its qualifier, so columns align.
const (
	fmtMutWrap       = "ᵍᵐ"
	fmtMutVarWrap    = "ᵍᵛ"
	fmtMutMethodLead = "ᵍᵐᵗ_"
	fmtScopedWrap    = "ᵍˢᶜᵒᵖ"
	fmtWrapLead      = "ᵍ"
)

// MaskTypeQualifiersForFmt rewrites `mut` and `scoped` type qualifiers into
// the wraps above so go/parser and go/format accept the file. If the file
// does not parse it returns the source with qualifiers blanked, so the
// caller's parse reports the real error at the right place.
func MaskTypeQualifiersForFmt(src []byte) ([]byte, bool) {
	stripped, quals := ScanTypeQualifiers(src)
	if len(quals) == 0 {
		return src, false
	}
	fset := token.NewFileSet()
	f, err := goparser.ParseFile(fset, "", stripped, goparser.SkipObjectResolution)
	if err != nil {
		return stripped, false
	}
	base := fset.File(f.Pos()).Base()
	type edit struct {
		pos, to, span int // span orders edits sharing a pos
		closer        bool
		text          string
	}
	var edits []edit
	// Drop each qualifier word and the blanks after it.
	for i := 0; i < len(src); {
		if src[i] == stripped[i] {
			i++
			continue
		}
		j := i
		for j < len(src) && (src[j] != stripped[j] || src[j] == ' ' || src[j] == '\t') {
			j++
		}
		edits = append(edits, edit{pos: i, to: j})
		i = j
	}
	seen := make(map[int]bool, len(quals))
	ifaceMethodNames := make(map[int]bool)
	ast.Inspect(f, func(n ast.Node) bool {
		if it, ok := n.(*ast.InterfaceType); ok && it.Methods != nil {
			for _, fd := range it.Methods.List {
				if len(fd.Names) == 1 {
					if _, isFunc := fd.Type.(*ast.FuncType); isFunc {
						ifaceMethodNames[int(fd.Names[0].Pos())-base] = true
					}
				}
			}
		}
		return true
	})
	clash := false
	ast.Inspect(f, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && strings.HasPrefix(id.Name, fmtWrapLead) {
			clash = true
		}
		if qualOnOperand(n) {
			return true
		}
		x, ok := n.(ast.Expr)
		if !ok || x == nil {
			return true
		}
		off := int(x.Pos()) - base
		q, ok := quals[off]
		if !ok || seen[off] {
			return true
		}
		seen[off] = true
		start, end, wrap := off, int(x.End())-base, fmtMutWrap
		span := end - start
		if q == TypeQualMut && ifaceMethodNames[off] {
			edits = append(edits, edit{pos: start, to: start, span: span, text: fmtMutMethodLead})
			return true
		}
		if q == TypeQualScoped {
			wrap = fmtScopedWrap
		} else if el, ok := x.(*ast.Ellipsis); ok && el.Elt != nil {
			start, wrap = int(el.Elt.Pos())-base, fmtMutVarWrap
			// One wider than its element, so `mut ...mut T` nests this wrap outside.
			span = end - start + 1
		}
		edits = append(edits,
			edit{pos: start, to: start, span: span, text: wrap + "["},
			edit{pos: end, to: end, span: span, closer: true, text: "]"})
		return true
	})
	if clash || len(seen) != len(quals) {
		return src, false // a wrap name in use, or a stray qualifier: let the caller fail
	}
	// At one pos: closers before openers, inner closers first, outer openers first.
	sort.Slice(edits, func(i, j int) bool {
		a, b := edits[i], edits[j]
		if a.pos != b.pos {
			return a.pos < b.pos
		}
		if a.closer != b.closer {
			return a.closer
		}
		if a.closer {
			return a.span < b.span
		}
		return a.span > b.span
	})
	var out bytes.Buffer
	out.Grow(len(stripped) + len(edits)*len(fmtScopedWrap))
	prev := 0
	for _, e := range edits {
		out.Write(stripped[prev:e.pos])
		out.WriteString(e.text)
		prev = e.to
	}
	out.Write(stripped[prev:])
	return out.Bytes(), true
}

// qualOnOperand reports whether n starts with an operand that owns a
// qualifier at n's position, so the operand is wrapped, not all of n
// (`ᵍᵐ[any](p).(type)`, `defer ᵍˢᶜᵒᵖ[func(){}]()`).
func qualOnOperand(n ast.Node) bool {
	switch n := n.(type) {
	case *ast.KeyValueExpr, *ast.TypeAssertExpr, *ast.CallExpr,
		*ast.BinaryExpr, *ast.IndexExpr, *ast.SliceExpr:
		return true
	case *ast.SelectorExpr:
		return !QualBindsSelector(n)
	}
	return false
}

// QualBindsSelector reports whether a qualifier before sx belongs to sx
// itself (`mut pkg.T`) rather than to its operand (`mut I(x).M()`).
func QualBindsSelector(sx *ast.SelectorExpr) bool {
	_, ok := sx.X.(*ast.Ident)
	return ok
}

// WrapTypeQualifiers wraps the expressions of a tree parsed from
// StripTypeQualifiers output as MaskTypeQualifiersForFmt would, given the
// qualifiers by position; printed nodes then unmask. undo restores the tree.
func WrapTypeQualifiers(root ast.Node, quals map[token.Pos]TypeQual) (undo func()) {
	if len(quals) == 0 {
		return func() {}
	}
	wrap := func(name string, x ast.Expr) ast.Expr {
		id := &ast.Ident{NamePos: x.Pos(), Name: name}
		return &ast.IndexExpr{X: id, Lbrack: x.Pos(), Index: x, Rbrack: x.End()}
	}
	ifaceMethodIdents := make(map[*ast.Ident]bool)
	ast.Inspect(root, func(n ast.Node) bool {
		if it, ok := n.(*ast.InterfaceType); ok && it.Methods != nil {
			for _, fd := range it.Methods.List {
				if len(fd.Names) == 1 {
					if _, isFunc := fd.Type.(*ast.FuncType); isFunc {
						ifaceMethodIdents[fd.Names[0]] = true
					}
				}
			}
		}
		return true
	})
	var renamed []*ast.Ident
	seen := make(map[token.Pos]bool, len(quals))
	astutil.Apply(root, func(c *astutil.Cursor) bool {
		x, ok := c.Node().(ast.Expr)
		if !ok || qualOnOperand(x) || seen[x.Pos()] {
			return true
		}
		if id, ok := x.(*ast.Ident); ok && strings.HasPrefix(id.Name, fmtWrapLead) {
			return false // our wrap, placed at its operand's position
		}
		q, ok := quals[x.Pos()]
		if !ok {
			return true
		}
		seen[x.Pos()] = true
		if id, ok := x.(*ast.Ident); ok && ifaceMethodIdents[id] && q == TypeQualMut {
			id.Name = fmtMutMethodLead + id.Name
			renamed = append(renamed, id)
			return true
		}
		if el, ok := x.(*ast.Ellipsis); ok && el.Elt != nil && q == TypeQualMut {
			el.Elt = wrap(fmtMutVarWrap, el.Elt) // walked next, as el's child
		} else if q == TypeQualScoped {
			c.Replace(wrap(fmtScopedWrap, x))
		} else {
			c.Replace(wrap(fmtMutWrap, x))
		}
		return true
	}, nil)
	return func() {
		for _, id := range renamed {
			id.Name = strings.TrimPrefix(id.Name, fmtMutMethodLead)
		}
		astutil.Apply(root, nil, func(c *astutil.Cursor) bool {
			if x, ok := c.Node().(ast.Expr); ok {
				if inner, q := UnwrapFmtQualExpr(x); q != TypeQualNone {
					c.Replace(inner)
				}
			}
			return true
		})
	}
}

// UnwrapFmtMutMethodName strips the temporary mut-method wrap prefix added by
// WrapTypeQualifiers, returning the original method name and whether it was mut.
func UnwrapFmtMutMethodName(name string) (string, bool) {
	if trimmed, ok := strings.CutPrefix(name, fmtMutMethodLead); ok {
		return trimmed, true
	}
	return name, false
}

// UnwrapFmtQualExpr returns the expression inside a wrap and its qualifier,
// or e and TypeQualNone if e is not a wrap.
func UnwrapFmtQualExpr(e ast.Expr) (ast.Expr, TypeQual) {
	ix, ok := e.(*ast.IndexExpr)
	if !ok {
		return e, TypeQualNone
	}
	if id, ok := ix.X.(*ast.Ident); ok {
		switch id.Name {
		case fmtMutWrap, fmtMutVarWrap:
			return ix.Index, TypeQualMut
		case fmtScopedWrap:
			return ix.Index, TypeQualScoped
		}
	}
	return e, TypeQualNone
}

// UnmaskTypeQualifiersFromFmt undoes MaskTypeQualifiersForFmt on formatted
// output. It reads tokens, so strings and comments are never changed.
func UnmaskTypeQualifiersFromFmt(src []byte) []byte {
	if !bytes.Contains(src, []byte(fmtWrapLead)) {
		return src
	}
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, nil, 0)
	type span struct {
		from, to int
		text     string
	}
	var spans []span
	var stack []bool // per open '[': is it a wrap's bracket
	prevTok, prevPos := token.ILLEGAL, -1
	pendingWrap, pendingFrom, pendingEnd, pendingText := false, 0, 0, ""
	pendingDots := -1
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		off := file.Offset(pos)
		switch tok {
		case token.IDENT:
			pendingWrap, pendingDots = false, -1
			if strings.HasPrefix(lit, fmtMutMethodLead) {
				spans = append(spans, span{off, off + len(fmtMutMethodLead), "mut "})
				break
			}
			switch lit {
			case fmtMutWrap, fmtScopedWrap, fmtMutVarWrap:
				pendingWrap, pendingFrom, pendingEnd = true, off, off+len(lit)
				pendingText = "mut "
				if lit == fmtScopedWrap {
					pendingText = "scoped "
				} else if lit == fmtMutVarWrap && prevTok == token.ELLIPSIS {
					// Put "mut " before "..."; a comment after "..." stays.
					pendingDots, pendingText = prevPos, ""
				}
			}
		case token.LBRACK:
			isWrap := pendingWrap && off == pendingEnd
			if isWrap {
				if pendingDots >= 0 {
					spans = append(spans, span{pendingDots, pendingDots, "mut "})
				}
				spans = append(spans, span{pendingFrom, off + 1, pendingText})
			}
			stack = append(stack, isWrap)
			pendingWrap = false
		case token.RBRACK:
			if n := len(stack); n > 0 {
				if stack[n-1] {
					spans = append(spans, span{off, off + 1, ""})
				}
				stack = stack[:n-1]
			}
			pendingWrap = false
		default:
			pendingWrap = false
		}
		prevTok, prevPos = tok, off
	}
	if len(spans) == 0 {
		return src
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].from < spans[j].from })
	var out bytes.Buffer
	out.Grow(len(src))
	prev := 0
	for _, sp := range spans {
		out.Write(src[prev:sp.from])
		out.WriteString(sp.text)
		prev = sp.to
	}
	out.Write(src[prev:])
	return out.Bytes()
}
