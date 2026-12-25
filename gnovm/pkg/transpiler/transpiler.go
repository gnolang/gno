// Package transpiler implements a source-to-source compiler for translating Gno
// code into Go code.
package transpiler

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/format"
	"go/parser"
	goscanner "go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gnolang/gno/gnovm/pkg/gnoenv"
	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/gnovm/stdlibs"
	"golang.org/x/tools/go/ast/astutil"
)

// ImportPrefix is the import path to the root of the gno repository, which should
// be used to create go import paths.
const ImportPrefix = "github.com/gnolang/gno"

// TranspileImportPath takes an import path s, and converts it into the full
// import path relative to the Gno repository.
func TranspileImportPath(s string) string {
	return ImportPrefix + "/" + PackageDirLocation(s)
}

// PackageDirLocation provides the supposed directory of the package, relative to the root dir.
//
// TODO(morgan): move out, this should go in a "resolver" package.
func PackageDirLocation(s string) string {
	switch {
	case !gno.IsStdlib(s):
		return "examples/" + s
	default:
		return "gnovm/stdlibs/" + s
	}
}

// ImportResolver maps a Gno import path to its location relative to the
// gno repo root. ok=false means the import is unresolvable.
type ImportResolver func(importPath string) (relPath string, ok bool)

// DefaultResolver returns "examples/<path>" for non-stdlibs and
// "gnovm/stdlibs/<path>" for stdlibs. When rootDir is non-empty it also
// checks the resolved path exists on disk.
func DefaultResolver(rootDir string) ImportResolver {
	return func(importPath string) (string, bool) {
		rel := PackageDirLocation(importPath)
		if rootDir == "" {
			return rel, true
		}
		if _, err := os.Stat(filepath.Join(rootDir, rel)); err != nil {
			return "", false
		}
		return rel, true
	}
}

// Result is returned by Transpile, returning the file's imports and output
// out the transpilation.
type Result struct {
	Imports    []*ast.ImportSpec
	Translated string
	File       *ast.File
}

// TODO: func TranspileFile: supports caching.
// TODO: func TranspilePkg: supports directories.

// TranspiledFilenameAndTags returns the filename and tags for transpiled files.
func TranspiledFilenameAndTags(gnoFilePath string) (targetFilename, tags string) {
	nameNoExtension := strings.TrimSuffix(filepath.Base(gnoFilePath), ".gno")
	switch {
	case strings.HasSuffix(gnoFilePath, "_filetest.gno"):
		tags = "gno && filetest"
		targetFilename = "." + nameNoExtension + ".gno.gen.go"
	case strings.HasSuffix(gnoFilePath, "_test.gno"):
		tags = "gno && test"
		targetFilename = "." + nameNoExtension + ".gno.gen_test.go"
	default:
		tags = "gno"
		targetFilename = nameNoExtension + ".gno.gen.go"
	}
	return
}

// Transpile performs transpilation on the given source code. tags can be
// used to specify build tags; filename helps generate useful error messages
// and discriminate between test and normal source files. Equivalent to
// [TranspileWithResolver] with a nil resolver.
func Transpile(source, tags, filename string) (*Result, error) {
	return TranspileWithResolver(source, tags, filename, nil)
}

// stripInheritedDirectives returns source with its directive comments
// neutralized, so the generated file only carries the directives
// [TranspileWithResolver] writes itself.
//
// A directive means nothing to the VM, but the output is Go, where the
// toolchain acts on it. Left in place:
//
//   - a "//go:build" line collides with the one written below, and `go build`
//     rejects the file outright: "multiple //go:build comments";
//   - "//go:generate" makes `go generate` run a command out of contract source;
//   - "//nolint" suppresses golangci-lint findings for whoever lints the
//     generated file, which is a poor thing to inherit from an audited
//     contract;
//   - "#nosec" does the same for gosec, which scans generated files by default;
//   - "//line" rewrites the positions the compiler reports, competing with the
//     "//line" written below for the same purpose.
//
// The comments are blanked rather than removed, keeping one line per line.
// Deleting them moved every position after them, which defeats the "//line"
// header: an error truly on line 7 of the source was reported on line 5.
// Blanking also keeps each CommentGroup non-empty, so a Doc field still
// pointing at one cannot become the empty group that ast.CommentGroup.Pos()
// panics on.
//
// The source text is rewritten before it is parsed, rather than the comments of
// the AST before it is printed. go/printer computes where a comment ends from
// the length of its text, to tell a doc comment from a floating one, and a
// replacement of another length under the old position misleads it: a floating
// directive one byte shorter than its marker was taken for a doc comment, and
// the blank line after it was lost. It also keeps an inherited "//line" out of
// the positions of parse errors.
//
// This cannot reach a directive that is not a comment: "//go:generate" at
// column 1 inside a raw string is string data here, and `go generate` -- which
// scans lines rather than parsing -- would still act on it. Rewriting string
// literals is not something a transpiler may do, so that case belongs to
// whoever validates the source.
func stripInheritedDirectives(source string) string {
	var (
		out  strings.Builder
		last int
		sc   goscanner.Scanner
	)
	file := token.NewFileSet().AddFile("", -1, len(source))
	sc.Init(file, []byte(source), nil, goscanner.ScanComments)
	for {
		pos, tok, lit := sc.Scan()
		if tok == token.EOF {
			break
		}
		if tok != token.COMMENT {
			continue
		}
		text := neutralizeDirective(lit)
		if text == lit {
			continue
		}
		// Find the end in the source: the scanner drops carriage returns from
		// lit, so its length can fall short.
		start, terminator := file.Offset(pos), "\n"
		if strings.HasPrefix(lit, "/*") {
			terminator = "*/"
		}
		// The first two bytes open the comment: "/*/" does not close it.
		n := strings.Index(source[start+2:], terminator)
		end := start + 2 + n
		if terminator == "*/" {
			if n < 0 {
				break // not terminated, which the parser reports
			}
			end += len(terminator)
		} else if n < 0 {
			end = len(source)
		}
		out.WriteString(source[last:start])
		// Keep as many carriage returns, for the scanner to drop again: they
		// too count when go/printer computes where the comment ends.
		dropped := strings.Count(source[start:end], "\r") - strings.Count(lit, "\r")
		out.WriteString(text[:2] + strings.Repeat("\r", dropped) + text[2:])
		last = end
	}
	out.WriteString(source[last:])
	return out.String()
}

// directiveMarker replaces a neutralized line comment. It is deliberately
// directive-shaped -- "[a-z0-9]+:[a-z0-9]", which go/ast counts as a directive
// -- and deliberately not a directive any tool acts on: "gno" is nobody's tool
// name, and it is neither //line, //extern, //export nor //nolint.
//
// The shape is load-bearing. An empty "//" in doc position is erased entirely:
// go/printer.formatDocComment renders it to nothing and intersperseComments
// then drops the line, which loses a line and moves every position after it --
// exactly what blanking exists to prevent. formatDocComment passes a directive
// through verbatim, so the line survives.
const (
	directiveMarker = "//gno:removed-directive"
	// Prose, deliberately: it replaces comments go/ast does not classify as
	// directives, and the substitution has to leave that classification alone.
	proseMarker = "removed directive"
)

// neutralizeDirective returns the comment with any directive in it rendered
// inert, preserving its line count so positions do not move.
func neutralizeDirective(text string) string {
	text = nosecRe.ReplaceAllString(text, "${1}_nosec")
	if strings.HasPrefix(text, "//") {
		// constraint.IsPlusBuild covers the legacy "// +build" form, which Go's
		// directive classifier excludes (it carries a space). Left alone,
		// go/printer synthesizes a matching "//go:build" line, which then
		// collides with the header written below and `go build` rejects the
		// file: "multiple //go:build comments".
		if gno.IsDirectiveComment(text) {
			return directiveMarker
		}
		// "//nolint" without a colon, "// nolint:...", and legacy "// +build"
		// are ordinary comments to go/ast even though tools act on them.
		// Replacing those with a directive-shaped marker would *change* their
		// classification, and formatDocComment extracts directives out of a doc
		// group and inserts a separator -- which adds a line and moves every
		// position after it. Keep each one in the class it started in.
		if isNolintComment(text) || constraint.IsPlusBuild(text) {
			// Its indentation decides whether formatDocComment reads the line
			// as text or as a code block.
			indent := text[2 : len(text)-len(strings.TrimLeft(text[2:], " \t"))]
			return "//" + indent + proseMarker
		}
		return text
	}
	if !strings.HasPrefix(text, "/*") {
		return text
	}
	// A block comment. Two ways it can carry a directive: the block itself is
	// a "/*line ...*/" directive, or -- because `go generate` scans physical
	// lines and never parses -- one of its inner lines begins with
	// "//go:generate", which runs even though it sits inside a comment.
	lines := strings.Split(text, "\n")
	if gno.IsDirectiveComment(text) {
		// Keep the delimiters and the line count, drop the content. A bare
		// "\n" per line is not enough: in doc position formatDocComment drops
		// blank lines, so a long block shrinks to two. It returns a block
		// untouched when every line starts with a star (allStars).
		return "/*" + strings.Repeat("\n *", len(lines)-1) + "*/"
	}
	changed := false
	for i, line := range lines {
		// Indentation is not protection: go/printer.stripCommonPrefix drops the
		// common leading prefix of a block comment's interior when printing, so
		// an indented "//go:generate ..." in the source lands at column 1 in the
		// output, which is where `go generate` looks. Match the line as it will
		// be printed, not as it was written.
		// The opening "/*" does not shelter a directive that follows it on the
		// same line: formatDocComment moves the opener onto a line of its own,
		// leaving the directive at column 1. Set it aside before matching, and
		// put it back when substituting.
		opener, work := "", line
		if i == 0 && strings.HasPrefix(work, "/*") {
			opener, work = "/*", work[2:]
		}
		trimmed := trimPrintedCommentPrefix(work)
		if !strings.HasPrefix(trimmed, "//go:generate ") &&
			!strings.HasPrefix(trimmed, "//go:generate\t") {
			continue
		}
		// Replace the directive, keep the line. Emptying it costs a line when
		// the block sits in doc position: formatDocComment re-renders the
		// comment and a blank interior renders to nothing, which is the drift
		// this whole approach exists to avoid.
		//
		// The leading prefix is preserved byte for byte, because
		// go/printer.stripCommonPrefix derives the block's indentation from
		// what its interior lines share. Substituting the whole line instead --
		// marker included -- changes that shared prefix and re-indents the
		// block's other lines, which moves more than it fixes.
		//
		// A "*/" sharing the line is kept, or the comment would not terminate
		// and Result.File hands the tree to callers.
		prefix := work[:len(work)-len(trimmed)]
		tail := ""
		if end := strings.Index(work, "*/"); end >= 0 {
			tail = work[end:]
		}
		lines[i] = opener + prefix + directiveMarker + tail
		changed = true
	}
	if !changed {
		return text
	}
	return strings.Join(lines, "\n")
}

// nosecRe matches a "#nosec" suppression, which gosec reads from line and block
// comments alike: at the start of any line of the comment, after optional
// whitespace, whatever follows the tag. Control characters count as whitespace
// here, because go/printer strips them (see trimPrintedCommentPrefix). (The
// "//gosec:disable" form is a directive by Go's rule.)
//
// Only the tag is to be replaced, by a word of the same length: go/printer lays
// out a line from its length, the whitespace it starts with and how it ends. The
// underscore of "_nosec" keeps "//_nosec:x" from being a directive.
var nosecRe = regexp.MustCompile(`(?m)^((?://|/\*)?[\x00-\x20\x{85}\p{Z}]*)#nosec`)

// trimPrintedCommentPrefix drops the leading bytes go/printer may strip from a
// line inside a block comment, so a directive can be recognised as it will
// appear in the output rather than as it was written.
//
// The predicate is go/printer's own (printer.go, stripCommonPrefix):
// `a[i] <= ' ' || a[i] == '*'`. Approximating it with a fixed cutset was wrong
// twice -- once missing tabs, once missing a vertical tab -- so it is copied
// rather than guessed at.
func trimPrintedCommentPrefix(line string) string {
	i := 0
	for i < len(line) && (line[i] <= ' ' || line[i] == '*') {
		i++
	}
	return line[i:]
}

// isNolintComment reports whether a comment suppresses golangci-lint findings.
// Not a directive by Go's rule -- bare "//nolint" carries no colon -- but it
// steers a Go tool reading the generated file, which is the reason the
// directives above are neutralized.
//
// Leading slashes and spaces are trimmed first because golangci-lint trims them
// too: "// nolint:gosec" suppresses exactly as "//nolint:gosec" does, so
// matching only the tight form would leave the spaced one working.
func isNolintComment(text string) bool {
	rest, ok := strings.CutPrefix(strings.TrimLeft(text, "/ \t"), "nolint")
	return ok && (rest == "" || rest[0] == ':' || rest[0] == ' ' || rest[0] == '\t')
}

// TranspileWithResolver is like [Transpile] but uses the supplied resolver
// for import lookups. A nil resolver falls back to [DefaultResolver].
func TranspileWithResolver(source, tags, filename string, resolver ImportResolver) (*Result, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filename, stripInheritedDirectives(source),
		// SkipObjectResolution -- unused here.
		// ParseComments -- so that they show up when re-building the AST.
		parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}

	isTestFile := strings.HasSuffix(filename, "_test.gno") || strings.HasSuffix(filename, "_filetest.gno")
	rootDir := gnoenv.RootDir()
	ctx := &transpileCtx{
		rootDir: rootDir,
	}
	stdlibPrefix := filepath.Join(ctx.rootDir, "gnovm", "stdlibs")
	if isTestFile {
		// XXX(morgan): this disables checking that a package exists (in examples or stdlibs)
		// when transpiling a test file. After all Gno functions, including those in
		// tests/imports.go are converted to native bindings, support should
		// be added for transpiling stdlibs only available in tests/stdlibs, and
		// enable as such "package checking" also on test files.
		ctx.rootDir = ""
	}
	if resolver == nil {
		resolver = DefaultResolver(ctx.rootDir)
	}
	ctx.importResolver = resolver
	absFilename, err := filepath.Abs(filename)
	if err != nil {
		return nil, fmt.Errorf("cannot get absolute path of filename: %w", err)
	}
	if after, ok := strings.CutPrefix(absFilename, stdlibPrefix); ok {
		// this is a standard library. Mark it in the options so the native
		// bindings resolve correctly.
		path := after
		path = filepath.ToSlash(filepath.Dir(path))
		path = strings.TrimLeft(path, "/")

		ctx.stdlibPath = path
	}

	transformed, err := ctx.transformFile(fset, f)
	if err != nil {
		return nil, fmt.Errorf("transpileAST: %w", err)
	}

	var out bytes.Buffer
	// Write file header
	out.WriteString("// Code generated by github.com/gnolang/gno. DO NOT EDIT.\n\n")
	if tags != "" {
		fmt.Fprintf(&out, "//go:build %s\n\n", tags)
	}
	// Add a //line directive so the go compiler outputs the original gno
	// filename and the file's position that corresponds to it.
	// See https://pkg.go.dev/cmd/compile#hdr-Compiler_Directives
	fmt.Fprintf(&out, "//line %s:1:1\n", filepath.Base(filename))

	// Write file content and format it.
	err = format.Node(&out, fset, transformed)
	if err != nil {
		return nil, fmt.Errorf("format.Node: %w", err)
	}

	res := &Result{
		Imports:    f.Imports,
		Translated: out.String(),
		File:       transformed,
	}
	return res, nil
}

type transpileCtx struct {
	rootDir        string
	importResolver ImportResolver
	// This should be set if we're working with a file from a standard library.
	// This allows us to easily check if a function has a native binding, and as
	// such modify its call expressions appropriately.
	stdlibPath string

	stdlibImports map[string]string // symbol -> import path
}

func (ctx *transpileCtx) transformFile(fset *token.FileSet, f *ast.File) (*ast.File, error) {
	var errs goscanner.ErrorList

	imports := astutil.Imports(fset, f)
	ctx.stdlibImports = make(map[string]string)

	// rewrite imports to point to stdlibs/ or examples/
	for _, paragraph := range imports {
		for _, importSpec := range paragraph {
			importPath, err := strconv.Unquote(importSpec.Path.Value)
			if err != nil {
				errs.Add(fset.Position(importSpec.Pos()), fmt.Sprintf("can't unquote import path %s: %v", importSpec.Path.Value, err))
				continue
			}

			rel, ok := ctx.importResolver(importPath)
			if !ok {
				errs.Add(fset.Position(importSpec.Pos()), fmt.Sprintf("import %q does not exist", importPath))
				continue
			}

			// Create mapping
			if gno.IsStdlib(importPath) {
				if importSpec.Name != nil {
					ctx.stdlibImports[importSpec.Name.Name] = importPath
				} else {
					// XXX: imperfect, see comment on transformCallExpr
					ctx.stdlibImports[gno.LastPathElement(importPath)] = importPath
				}
			}

			importSpec.Path.Value = strconv.Quote(ImportPrefix + "/" + rel)
		}
	}

	// custom handler
	node := astutil.Apply(f,
		// pre
		func(c *astutil.Cursor) bool {
			switch node := c.Node().(type) {
			case *ast.FuncDecl:
				// is function declaration without body?
				// -> delete (native binding)
				if node.Body == nil {
					c.Delete()
					return false // don't attempt to traverse children
				}
				if node.Recv == nil && node.Name.Name == "init" && node.Type.Params.NumFields() == 1 {
					p0 := node.Type.Params.List[0]
					if id, ok := p0.Type.(*ast.Ident); ok && id.Name == "realm" {
						node.Type.Params = nil
						node.Body.List = slices.Insert(node.Body.List, 0, ast.Stmt(&ast.AssignStmt{
							Lhs: []ast.Expr{p0.Names[0]},
							Tok: token.DEFINE,
							Rhs: []ast.Expr{&ast.CallExpr{
								// converted later
								Fun:  &ast.Ident{Name: "realm"},
								Args: []ast.Expr{&ast.Ident{Name: "nil"}},
							}},
						}))
					}
				}
			case *ast.CallExpr:
				// is function call to a native function?
				// -> rename if unexported, apply `nil,` for the first arg if necessary
				return ctx.transformCallExpr(c, node, fset, f)
			}

			return true
		},

		// post
		func(c *astutil.Cursor) bool {
			switch node := c.Node().(type) {
			case *ast.Field:
				if ct := convertBuiltinType(node.Type, fset, f); ct != nil {
					// convert type in struct field or param in general.
					node.Type = ct
				}
			case *ast.TypeSpec:
				if ct := convertBuiltinType(node.Type, fset, f); ct != nil {
					node.Type = ct
				}
			case *ast.StarExpr:
				if ct := convertBuiltinType(node.X, fset, f); ct != nil {
					node.X = ct
				}
			case *ast.ArrayType:
				if ct := convertBuiltinType(node.Elt, fset, f); ct != nil {
					node.Elt = ct
				}
			case *ast.Ellipsis:
				if ct := convertBuiltinType(node.Elt, fset, f); ct != nil {
					node.Elt = ct
				}
			case *ast.MapType:
				if ct := convertBuiltinType(node.Key, fset, f); ct != nil {
					node.Key = ct
				}
				if ct := convertBuiltinType(node.Value, fset, f); ct != nil {
					node.Value = ct
				}
			case *ast.TypeAssertExpr:
				if ct := convertBuiltinType(node.Type, fset, f); ct != nil {
					node.Type = ct
				}
			case *ast.TypeSwitchStmt:
				for _, node := range node.Body.List {
					if cc, isCaseClause := node.(*ast.CaseClause); isCaseClause {
						for idx, t := range cc.List {
							if ct := convertBuiltinType(t, fset, f); ct != nil {
								cc.List[idx] = ct
							}
						}
					}
				}
			case *ast.ValueSpec:
				if ct := convertBuiltinType(node.Type, fset, f); ct != nil {
					node.Type = ct
				}
			case *ast.CallExpr:
				id, ok := node.Fun.(*ast.Ident)
				if !ok {
					break
				}
				if ct := convertBuiltinType(id, fset, f); ct != nil {
					node.Fun = ct
					break
				}
				// perform in post as the first arg in these functions may be a closure or
				// other type which needs earlier processing.
				switch id.Name {
				case "istypednil":
					if len(node.Args) != 1 {
						panic(fmt.Sprintf("invalid istypednil() call with %d args", len(node.Args)))
					}
					c.Replace(&ast.BinaryExpr{
						X:  node.Args[0],
						Op: token.NEQ,
						Y:  ast.NewIdent("nil"),
						// It's not exactly this, but it's close enough
						// and it might be better prefer if we removed the global anyway: https://github.com/gnolang/gno/pull/4259
					})
				case "revive":
					if len(node.Args) != 1 {
						panic(fmt.Sprintf("invalid istypednil() call with %d args", len(node.Args)))
					}

					// Writing this with AST types is much more complex; parse
					// the resulting expression and replace `X` with the
					// argument of revive().
					x, err := parser.ParseExpr(`
func() (__revive_recover any) {
	defer func() { __revive_recover = recover() }()
	X()
	return
}()`)
					if err != nil {
						panic(err)
					}
					es := x.(*ast.CallExpr).
						Fun.(*ast.FuncLit).
						Body.List[1].(*ast.ExprStmt).
						X.(*ast.CallExpr)
					es.Fun = node.Args[0]
					c.Replace(x)
				}
			}

			return true
		},
	)
	return node.(*ast.File), errs.Err()
}

func convertBuiltinType(ide ast.Expr, fset *token.FileSet, f *ast.File) ast.Expr {
	id, ok := ide.(*ast.Ident)
	if !ok {
		return nil
	}
	switch id.Name {
	case "realm",
		"address",
		"gnocoin",
		"gnocoins":
		return builtinRef(fset, f, string(id.Name[0]-('a'-'A'))+id.Name[1:])
	}
	return nil
}

// builtinRef returns a reference to name in the builtin shims package,
// importing the package into f.
func builtinRef(fset *token.FileSet, f *ast.File, name string) *ast.SelectorExpr {
	astutil.AddNamedImport(fset, f, "__transpile_builtin", TranspileImportPath("builtin"))
	return &ast.SelectorExpr{X: ast.NewIdent("__transpile_builtin"), Sel: ast.NewIdent(name)}
}

func (ctx *transpileCtx) transformCallExpr(c *astutil.Cursor, ce *ast.CallExpr, fset *token.FileSet, f *ast.File) bool {
	switch fe := ce.Fun.(type) {
	case *ast.SelectorExpr:
		// XXX: This is not correct in 100% of cases. If I shadow the `std` symbol, and
		// its replacement is a type with the method AssertOriginCall, this system
		// will incorrectly add a `nil` as the first argument.
		// A full fix requires understanding scope; the Go standard library recommends
		// using go/types, which for proper functioning requires an importer
		// which can work with Gno. This is deferred for a future PR.
		id, ok := fe.X.(*ast.Ident)
		if !ok {
			break
		}
		ip, ok := ctx.stdlibImports[id.Name]
		if !ok {
			break
		}
		// Because it's an import, the symbol is always exported, so no need for the
		// X_ prefix we add below.
		if nat := stdlibs.FindNative(ip, gno.Name(fe.Sel.Name)); nat != nil {
			nativeArgs(nat, ce, fset, f)
		}

	case *ast.Ident:
		// cross(rlm) is a gno-level sentinel for explicit cross-realm
		// dispatch; the preprocessor handles its actual lowering. For
		// the gno-to-go transpile build, treat it as a pass-through
		// identity so the resulting Go code compiles.
		if fe.Name == "cross" && len(ce.Args) == 1 {
			c.Replace(ce.Args[0])
			return true
		}
		// Is this a native binding?
		// Note: this is only useful within packages like `std` and `math`.
		// The logic here is not robust to be generic. It does not account for locally
		// defined scope. However, because native bindings have a narrowly defined and
		// controlled scope (standard libraries) this will work for our usecase.
		nat := stdlibs.FindNative(ctx.stdlibPath, gno.Name(fe.Name))
		if ctx.stdlibPath != "" && nat != nil {
			nativeArgs(nat, ce, fset, f)
			if !fe.IsExported() {
				// Prefix unexported names with X_, per native binding convention
				// (to export the symbol within Go).
				fe.Name = "X_" + fe.Name
			}
		}
	}
	return true
}

// nativeArgs fits the arguments of a call to nat to its Go signature: an
// argument the Go function takes as a gno.TypedValue is converted to one, and
// a nil machine goes first if it takes a machine.
func nativeArgs(nat *stdlibs.NativeFunc, ce *ast.CallExpr, fset *token.FileSet, f *ast.File) {
	for i, arg := range ce.Args {
		if nat.IsTypedValueParam(i) {
			ce.Args[i] = &ast.CallExpr{Fun: builtinRef(fset, f, "TypedValue"), Args: []ast.Expr{arg}}
		}
	}
	if nat.HasMachineParam() {
		ce.Args = append([]ast.Expr{ast.NewIdent("nil")}, ce.Args...)
	}
}
