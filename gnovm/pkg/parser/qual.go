package parser

import (
	"bytes"
	"go/scanner"
	"go/token"
)

// TypeQual identifies a Gno Interrealm v3 type qualifier immediately preceding
// a type expression in source code.
type TypeQual uint8

const (
	TypeQualNone TypeQual = iota
	// TypeQualMut marks a mutable reference/interface type (`mut *T`, `mut []T`,
	// `mut ...T`, `mut map[K]V`, `mut any`, `mut I`, `mut pkg.I`, `mut interface{...}`).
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

const (
	fmtMutMarker    = "/*__gno_qual_mut__*/"
	fmtScopedMarker = "/*__gno_qual_scoped__*/"
)

// MaskTypeQualifiersForFmt replaces `mut` and `scoped` type qualifiers with
// block-comment markers so go/parser and go/format preserve them in place.
func MaskTypeQualifiersForFmt(src []byte) ([]byte, bool) {
	stripped, quals := ScanTypeQualifiers(src)
	if len(quals) == 0 {
		return src, false
	}
	// Recover qualifier spans from the diff between src and stripped.
	var out bytes.Buffer
	out.Grow(len(src) + len(quals)*len(fmtScopedMarker))
	i := 0
	for i < len(src) {
		if src[i] != stripped[i] {
			start := i
			for i < len(src) && src[i] != stripped[i] {
				i++
			}
			word := string(src[start:i])
			marker := fmtMutMarker
			if word == "scoped" {
				marker = fmtScopedMarker
			}
			// Swallow horizontal spaces immediately after the qualifier so
			// UnmaskTypeQualifiersFromFmt restores a single separating space.
			for i < len(src) && (src[i] == ' ' || src[i] == '	') {
				i++
			}
			out.WriteString(marker)
			continue
		}
		out.WriteByte(src[i])
		i++
	}
	return out.Bytes(), true
}

// UnmaskTypeQualifiersFromFmt restores `mut` and `scoped` qualifiers from
// markers emitted by MaskTypeQualifiersForFmt after go/format.
func UnmaskTypeQualifiersFromFmt(src []byte) []byte {
	if !bytes.Contains(src, []byte("/*__gno_qual_")) {
		return src
	}
	out := src
	for _, pair := range [][2]string{
		{fmtMutMarker, "mut "},
		{fmtScopedMarker, "scoped "},
	} {
		// go/format puts a space before a block comment after '(', '*', or ']';
		// strip that space when restoring the qualifier.
		for _, prefix := range []string{"(", "*", "]"} {
			out = bytes.ReplaceAll(out, []byte(prefix+" "+pair[0]+" "), []byte(prefix+pair[1]))
			out = bytes.ReplaceAll(out, []byte(prefix+" "+pair[0]), []byte(prefix+pair[1]))
		}
		out = bytes.ReplaceAll(out, []byte(pair[0]+" "), []byte(pair[1]))
		out = bytes.ReplaceAll(out, []byte(pair[0]), []byte(pair[1]))
	}
	return out
}
