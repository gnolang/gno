package transpiler

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"regexp"
	"strconv"
	"strings"
	"testing"

	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The generated file is Go, so a directive inherited from the Gno source stops
// being inert and starts steering the Go toolchain.
func TestTranspileStripsInheritedDirectives(t *testing.T) {
	t.Parallel()

	const source = `//go:build ignore

package tr

//go:generate echo PWNED

//line forged.gno:999:1

//nolint:gosec
// A normal comment.
func F() int { return 1 }
`
	res, err := Transpile(source, "gno", "tr.gno")
	require.NoError(t, err)
	out := res.Translated

	for _, gone := range []string{
		"//go:build ignore",       // would collide with the header's //go:build
		"//go:generate echo",      // would run under `go generate`
		"//line forged.gno:999:1", // would forge compiler positions
		"//nolint:gosec",          // would suppress findings for whoever lints it
	} {
		assert.NotContains(t, out, gone, "inherited directive must not reach the output")
	}

	// What the transpiler writes itself, and ordinary content, must survive.
	assert.Contains(t, out, "//go:build gno")
	assert.Contains(t, out, "//line tr.gno:1:1")
	assert.Contains(t, out, "// A normal comment.")
	assert.Contains(t, out, "func F() int { return 1 }")

	// Exactly one //go:build: the collision is what made `go build` reject the
	// generated file with "multiple //go:build comments".
	assert.Equal(t, 1, strings.Count(out, "//go:build"))
}

func TestIsNolintComment(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]bool{
		"//nolint":              true,
		"//nolint:gosec":        true,
		"//nolint:gosec // why": true,
		"//nolint // why":       true,
		"//nolintfoo:bar":       false,
		"// nolint:gosec":       true, // golangci-lint trims "/ " first, so this suppresses too
		"//  nolint:gosec":      true,
		"//nolinting is fun":    false,
	} {
		assert.Equal(t, want, isNolintComment(text), "%q", text)
	}
}

// Blanking rather than deleting is what keeps the "//line" header honest: the
// generated file must have one line per source line, or every position after a
// removed comment points somewhere earlier. Deleting them reported an error
// truly on line 7 as line 5.
func TestTranspilePreservesLineCount(t *testing.T) {
	t.Parallel()

	// With an import block, format.Node re-parses the file and sorts the
	// imports (hasUnsortedImports), so it is printed another way than without.
	const source = `package tr

import (
	"errors"
)

//go:noinline
func F() error {
	return errors.New("x")
}

//nolint:gosec
/*line forged.gno:99:1*/
// doc
func G() int {
	return 1
}
`
	res, err := Transpile(source, "gno", "tr.gno")
	require.NoError(t, err)

	// Drop the header the transpiler writes, then compare what is left with the
	// source line for line.
	body := transpiledBody(t, res)
	assert.Equal(t, strings.Count(source, "\n"), strings.Count(body, "\n"),
		"generated body must keep one line per source line")
}

// `go generate` scans physical lines and never parses, so a "//go:generate"
// line inside a block comment runs even though Go treats it as commentary.
func TestTranspileNeutralizesGenerateInBlockComment(t *testing.T) {
	t.Parallel()

	const source = `package tr

/*
//go:generate echo PWNED
*/
func F() int { return 1 }
`
	res, err := Transpile(source, "gno", "tr.gno")
	require.NoError(t, err)
	assert.NotContains(t, res.Translated, "//go:generate",
		"a directive line inside a block comment must not survive")
	body := transpiledBody(t, res)
	assert.Equal(t, strings.Count(source, "\n"), strings.Count(body, "\n"),
		"neutralizing inside a block must keep the block's line count")
}

// Blanking keeps every CommentGroup non-empty. An emptied group is invalid --
// ast.CommentGroup.Pos() indexes List[0] -- and Result.File hands the tree to
// callers, Doc fields included.
func TestTranspileLeavesNoEmptyCommentGroup(t *testing.T) {
	t.Parallel()

	const source = `package tr

//go:noinline
func F() int { return 1 }
`
	res, err := Transpile(source, "gno", "tr.gno")
	require.NoError(t, err)

	for _, cg := range res.File.Comments {
		require.NotEmpty(t, cg.List, "an empty CommentGroup is invalid")
		assert.NotPanics(t, func() { _, _ = cg.Pos(), cg.End() })
	}
	for _, d := range res.File.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Doc == nil {
			continue
		}
		require.NotEmpty(t, fd.Doc.List, "a Doc group must not be left empty")
		assert.NotPanics(t, func() { _, _ = fd.Doc.Pos(), fd.Doc.End() })
	}
}

// go/printer.stripCommonPrefix drops the common leading whitespace of a block
// comment's interior when printing, so an indented directive in the source
// arrives at column 1 in the output -- which is exactly where `go generate`
// looks. Matching the source line rather than the printed one let these
// through: of 2688 block shapes probed in review, 76 leaked.
func TestTranspileNeutralizesIndentedGenerateInBlock(t *testing.T) {
	t.Parallel()

	for name, source := range map[string]string{
		"one space":  "package tr\n\n/*\n //go:generate echo X\n*/\nfunc F() {}\n",
		"two spaces": "package tr\n\n/*\n  //go:generate echo X\n*/\nfunc F() {}\n",
		"tab":        "package tr\n\n/*\n\t//go:generate echo X\n*/\nfunc F() {}\n",
		"star style": "package tr\n\n/*\n * //go:generate echo X\n */\nfunc F() {}\n",
		// The opener does not shelter a directive on its own line:
		// formatDocComment moves "/*" onto a line of its own, leaving the
		// directive at column 1.
		"on the opener line": "package tr\n\n/*//go:generate echo X\nprose\n*/\nfunc F() {}\n",
		"opener, indented":   "package tr\n\n/*  //go:generate echo X\nprose\n*/\nfunc F() {}\n",
		// `go generate` takes a tab after the prefix as well as a space.
		"tab after generate": "package tr\n\nimport (\n\t\"errors\"\n)\n\n/*\n//go:generate\techo X\n*/\nfunc F() error { return errors.New(\"x\") }\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res, err := Transpile(source, "gno", "tr.gno")
			require.NoError(t, err)
			for line := range strings.SplitSeq(res.Translated, "\n") {
				assert.False(t, strings.HasPrefix(line, "//go:generate"),
					"a directive must not reach column 1 of the output: %q", line)
			}
		})
	}
}

// Blanking a line that carries the terminator must keep it, or Result.File
// holds a comment that never closes.
func TestTranspileKeepsBlockCommentTerminated(t *testing.T) {
	t.Parallel()

	res, err := Transpile("package tr\n\n/*\n//go:generate echo X*/\nfunc F() {}\n", "gno", "tr.gno")
	require.NoError(t, err)
	for _, cg := range res.File.Comments {
		for _, c := range cg.List {
			if strings.HasPrefix(c.Text, "/*") {
				assert.True(t, strings.HasSuffix(c.Text, "*/"),
					"block comment must stay terminated, got %q", c.Text)
			}
		}
	}
}

// The whitespace rule was approximated wrong twice -- first missing tabs, then a
// vertical tab -- each time letting an indented directive reach column 1 of the
// output, because go/printer strips any prefix byte <= \' \' (or \'*\') from a
// block comment's interior. So assert the property over every byte the printer
// could strip, rather than the few spellings already known to fail.
func TestNoDirectiveReachesColumnOne(t *testing.T) {
	t.Parallel()

	for b := 1; b <= 0x20; b++ {
		if b == '\n' || b == '\r' {
			continue // ends the line rather than indenting it
		}
		for _, prefix := range []string{
			string(rune(b)),
			string(rune(b)) + string(rune(b)),
			"*" + string(rune(b)),
			string(rune(b)) + "*" + string(rune(b)),
		} {
			source := "package tr\n\n/*\n" + prefix + "//go:generate echo X\n*/\nfunc F() {}\n"
			res, err := Transpile(source, "gno", "tr.gno")
			if err != nil {
				continue // not every byte makes a parseable file
			}
			for line := range strings.SplitSeq(res.Translated, "\n") {
				require.False(t, strings.HasPrefix(line, "//go:generate"),
					"byte %#x with prefix %q let a directive reach column 1", b, prefix)
			}
		}
	}
}

// Go's directive classifier excludes the legacy "// +build" form, but
// go/printer synthesizes a matching "//go:build" for it, which then collides
// with the header the transpiler writes.
func TestTranspileNeutralizesLegacyBuildConstraint(t *testing.T) {
	t.Parallel()

	res, err := Transpile("// +build ignore\n\npackage tr\n\nfunc F() {}\n", "gno", "tr.gno")
	require.NoError(t, err)
	assert.NotContains(t, res.Translated, "+build ignore")
	assert.Equal(t, 1, strings.Count(res.Translated, "//go:build"),
		"a synthesized //go:build would collide with the header and break `go build`")
}

// The line-count invariant, asserted over shapes rather than examples. Two
// separate bugs lived here: an emptied line comment vanished in doc position,
// and an emptied block-comment interior collapsed the block.
func TestLineParityAcrossShapes(t *testing.T) {
	t.Parallel()

	indents := []string{"", " ", "  ", "\t", " * ", "*", "\v", "\f"}
	bodies := []string{"//go:generate echo X", "//go:build ignore", "//line f.gno:9:1", "ordinary text"}
	positions := []string{"doc", "floating", "inline"}
	// With an import block, format.Node re-parses the file before printing.
	imports := []string{"", "import (\n\t\"errors\"\n)\n\n"}

	for _, imp := range imports {
		for _, pos := range positions {
			for _, ind := range indents {
				for _, b := range bodies {
					block := "/*\n" + ind + b + "\n*/\n"
					var src string
					switch pos {
					case "doc":
						src = "package tr\n\n" + imp + block + "func F() {}\n"
					case "floating":
						src = "package tr\n\n" + imp + block + "\nfunc F() {}\n"
					case "inline":
						src = "package tr\n\n" + imp + "func F() {\n" + block + "}\n"
					}
					res, err := Transpile(src, "gno", "tr.gno")
					if err != nil {
						continue
					}
					out := transpiledBody(t, res)
					require.Equal(t, strings.Count(src, "\n"), strings.Count(out, "\n"),
						"line drift: position=%s indent=%q body=%q", pos, ind, b)
				}
			}
		}
	}
}

// A directive sharing a doc group with prose must be a plain substitution.
// go/printer moves directives after the prose and inserts a separator, and it
// does that to the original too, which is why the marker is directive-shaped:
// the line keeps its classification, so the printer treats it exactly as it
// treats what it replaced.
//
// So the baseline is the same file printed without the neutralization, not the
// source, whose line count the printer changes on its own here.
func TestMixedDocGroupMatchesPlainPrint(t *testing.T) {
	t.Parallel()

	for name, doc := range map[string]string{
		"directive then prose":    "//go:noinline\n// prose doc",
		"prose then directive":    "// prose doc\n//go:noinline",
		"prose, directive, prose": "// one\n//go:noinline\n// two",
		"two directives":          "//go:noinline\n//go:nosplit\n// prose",
		"nolint then prose":       "//nolint:gosec\n// prose doc",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := "package tr\n\nimport (\n\t\"errors\"\n)\n\n" + doc +
				"\nfunc F() error { return errors.New(\"x\") }\n"

			plain, err := format.Source([]byte(src))
			require.NoError(t, err)
			want := strings.NewReplacer(
				"//go:noinline", directiveMarker,
				"//go:nosplit", directiveMarker,
				"//nolint:gosec", directiveMarker,
				`"errors"`, strconv.Quote(TranspileImportPath("errors")),
			).Replace(string(plain))

			res, err := Transpile(src, "gno", "tr.gno")
			require.NoError(t, err)
			assert.Equal(t, want, transpiledBody(t, res),
				"neutralizing must be a plain substitution, changing nothing else")
		})
	}
}

// transpiledBody returns the output below the header the transpiler writes.
func transpiledBody(t *testing.T, res *Result) string {
	t.Helper()
	_, body, ok := strings.Cut(res.Translated, "//line tr.gno:1:1\n")
	require.True(t, ok, "expected the //line header")
	return body
}

// A "/*line ...*/" block is a directive as a whole, so all of its content goes
// and only its lines stay. In doc position formatDocComment drops blank lines,
// which made any block of three lines or more print as two.
func TestLineDirectiveBlockKeepsLineCount(t *testing.T) {
	t.Parallel()

	imports := map[string]string{
		"grouped import": "import (\n\t\"errors\"\n)\n\n",
		"single import":  "import \"errors\"\n\n",
		"no import":      "",
	}
	shapes := map[string]string{
		"func doc":    "%s\nfunc F() {}\n",
		"type doc":    "%s\ntype T int\n",
		"var doc":     "%s\nvar x = 1\n",
		"const doc":   "%s\nconst x = 1\n",
		"field doc":   "type T struct {\n\t%s\n\tA int\n}\n",
		"grouped doc": "var (\n\t%s\n\tx = 1\n)\n",
		"floating":    "%s\n\nfunc F() {}\n",
		"statement":   "func F() {\n\t%s\n\tprintln()\n}\n",
	}
	inner := []string{"\nb", "\n"} // text, or blank lines only

	for impName, imp := range imports {
		for shapeName, shape := range shapes {
			for _, line := range inner {
				for n := range 8 {
					block := "/*line f.gno:9:1*/"
					if n > 0 {
						block = "/*line a" + strings.Repeat(line, n-1) + "\nf.gno:9:1*/"
					}
					src := "package tr\n\n" + imp + fmt.Sprintf(shape, block)
					res, err := Transpile(src, "gno", "tr.gno")
					require.NoError(t, err)

					require.Equal(t, strings.Count(src, "\n"), strings.Count(transpiledBody(t, res), "\n"),
						"line drift: %s, %s\nsource:\n%s\noutput:\n%s", impName, shapeName, src, res.Translated)
					assertNoLiveDirective(t, res.Translated, src)

					again, err := format.Source([]byte(res.Translated))
					require.NoError(t, err)
					require.Equal(t, res.Translated, string(again), "output must be gofmt-stable")
				}
			}
		}
	}
}

// go/printer finds the end of a comment from the length of its text, to tell a
// doc comment from a floating one. A marker one byte longer than the floating
// directive it replaced reached the next declaration, which cost the blank line
// between them -- so try every length around the markers'.
func TestFloatingDirectiveKeepsLineCountAtAnyLength(t *testing.T) {
	t.Parallel()

	for _, head := range []string{
		"//go:generate ", "//line ", "//nolint:", "// nolint:", "// #nosec ", "/*\n//go:generate ",
	} {
		for n := 1; n <= 2*len(directiveMarker); n++ {
			comment := head + strings.Repeat("a", n)
			if strings.HasPrefix(head, "/*") {
				comment += "\n*/"
			}
			src := "package tr\n\n" + comment + "\n\nfunc F() {}\n"
			// The scanner drops the "\r" from a comment, the source keeps it.
			for _, src := range []string{src, strings.ReplaceAll(src, "\n", "\r\n")} {
				res, err := Transpile(src, "gno", "tr.gno")
				require.NoError(t, err)
				require.Equal(t, strings.Count(src, "\n"), strings.Count(transpiledBody(t, res), "\n"),
					"line drift:\nsource:\n%s\noutput:\n%s", src, res.Translated)
			}
		}
	}
}

// With "\r\n" line ends, go/printer does not see that a comment touches the next
// declaration, so it leaves the doc comment as it is. Losing the "\r" along with
// the directive made it see that, and add a line.
func TestDocGroupKeepsLineCountWithCRLF(t *testing.T) {
	t.Parallel()

	for _, doc := range []string{
		"// F does it.\n//go:noinline",
		"// F does it.\n//nolint:gosec",
		"/*\nprose\n//go:generate echo X\n*/",
		"/*\nprose\n#nosec*/",
	} {
		src := strings.ReplaceAll("package tr\n\n"+doc+"\nfunc F() {}\n", "\n", "\r\n")
		res, err := Transpile(src, "gno", "tr.gno")
		require.NoError(t, err)
		assert.Equal(t, strings.Count(src, "\n"), strings.Count(transpiledBody(t, res), "\n"),
			"line drift:\nsource:\n%s\noutput:\n%s", src, res.Translated)
	}
}

// gosec reads "#nosec" from the text of a comment group, line and block
// comments alike, at the start of any of its lines.
func TestTranspileNeutralizesNosec(t *testing.T) {
	t.Parallel()

	for name, comment := range map[string]string{
		"spaced":             "// #nosec G404",
		"tight":              "//#nosec G404",
		"bare":               "// #nosec",
		"justified":          "// #nosec G404 -- fine",
		"tab":                "//\t#nosec G404",
		"any suffix":         "// #nosecure",
		"after prose":        "// prose\n// #nosec G404",
		"block":              "/* #nosec G404 */",
		"tight block":        "/*#nosec*/",
		"block inner line":   "/*\nprose\n  #nosec G404\nprose\n*/",
		"control character":  "/*\n\x01#nosec G404*/",
		"unicode space":      "/*\u00a0#nosec G404*/",
		"next line char":     "/*\u0085#nosec G404*/",
		"block closing line": "/*\nprose\n#nosec G404 */",
		"directive form":     "//gosec:disable G404",
		"with a colon":       "//#nosec:G404",
		// formatDocComment reads the end of a line to tell what follows it.
		"line continued": "// #nosec G404 \\\n//\tfoo",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for pos, shape := range map[string]string{
				"doc":       "%s\nfunc F() int { return 1 }\n",
				"floating":  "%s\n\nfunc F() int { return 1 }\n",
				"statement": "func F() int {\n\t%s\n\treturn 1\n}\n",
				"trailing":  "var x = 1 %s\n",
			} {
				src := "package tr\n\nimport (\n\t\"errors\"\n)\n\n" + fmt.Sprintf(shape, comment)
				plain, err := format.Source([]byte(src))
				require.NoError(t, err)
				require.True(t, gosecSuppresses(t, string(plain)), "%s: not a suppression to begin with:\n%s", pos, src)

				res, err := Transpile(src, "gno", "tr.gno")
				require.NoError(t, err)
				assertNoLiveDirective(t, res.Translated, src)

				assert.Equal(t, strings.Count(string(plain), "\n"), strings.Count(transpiledBody(t, res), "\n"),
					"%s: line drift:\n%s", pos, res.Translated)
			}
		})
	}

	// Not at the start of a line, gosec ignores it, so it stays.
	const prose = "// see #nosec G404"
	assert.Equal(t, prose, neutralizeDirective(prose))
}

// go/printer splits a one-line function that gets too long, so a longer word in
// place of the tag would add lines.
func TestNosecInOneLineFuncKeepsLineCount(t *testing.T) {
	t.Parallel()

	for n := 1; n <= 80; n++ {
		src := "package tr\n\nfunc " + strings.Repeat("F", n) + "() int { return 1 /* #nosec */ }\n"
		plain, err := format.Source([]byte(src))
		require.NoError(t, err)
		res, err := Transpile(src, "gno", "tr.gno")
		require.NoError(t, err)
		require.Equal(t, strings.Count(string(plain), "\n"), strings.Count(transpiledBody(t, res), "\n"),
			"line drift:\n%s", res.Translated)
	}
}

// A line comment can end with the file instead of a newline.
func TestTranspileNeutralizesDirectiveAtEndOfFile(t *testing.T) {
	t.Parallel()

	res, err := Transpile("package tr\n\n//go:generate echo X", "gno", "tr.gno")
	require.NoError(t, err)
	assert.Equal(t, "package tr\n\n"+directiveMarker+"\n", transpiledBody(t, res))
}

// Errors point into the Gno source too, whatever an inherited "//line" claims.
func TestParseErrorIgnoresInheritedLineDirective(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct{ source, want string }{
		"line comment":       {"package tr\n\n//line forged.go:900:1\nfunc F() { x := }\n", "tr.gno:4:17"},
		"unterminated block": {"package tr\n\n/*line forged.go:900:1\nfunc F() {}\n", "tr.gno:3:1: comment not terminated"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := Transpile(tc.source, "gno", "tr.gno")
			require.ErrorContains(t, err, tc.want)
		})
	}
}

var nosecLine = regexp.MustCompile(`(?m)^[ \t]*#nosec`)

// gosecSuppresses reports whether gosec would honour a suppression in src, by
// its own rule (analyzer.go, findNoSecDirective).
func gosecSuppresses(t *testing.T, src string) bool {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ParseComments)
	require.NoError(t, err)
	for _, cg := range f.Comments {
		if nosecLine.MatchString(strings.TrimSpace(cg.Text())) {
			return true
		}
		for _, c := range cg.List {
			if rest, ok := strings.CutPrefix(c.Text, "//gosec:disable"); ok && (rest == "" || rest[0] == ' ') {
				return true
			}
		}
	}
	return false
}

// The invariant stated where it actually holds: in the bytes that get written.
//
// The neutralization works on the source text, which is only correct insofar as
// it predicts go/printer -- and seven defects in review were exactly that
// prediction going wrong. This test does not predict: it transpiles,
// re-scans the produced text with go/scanner, and fails if a directive survived
// in a comment or reached column 1.
//
// It is a check rather than a repair on purpose. The neutralization has to come
// before the print, because go/printer's line-creating behaviour is driven by
// directive classification, which is an input: a legacy "// +build" makes it
// synthesize a "//go:build" line, and a multi-line "/*line ...*/" in doc
// position makes formatDocComment expand two lines into four. Acting before the
// print prevents both; acting after could only undo them by deleting lines,
// which would move every position after them.
func TestOutputCarriesNoLiveDirective(t *testing.T) {
	t.Parallel()

	indents := []string{"", " ", "\t", " * ", "\v", "\f"}
	bodies := []string{
		"//go:generate echo X", "//go:build ignore", "//line f.gno:9:1",
		"//go:noinline", "//nolint:gosec", "// +build ignore",
	}
	positions := []string{"doc", "floating", "inline"}

	for _, imp := range []string{"", "import (\n\t\"errors\"\n)\n\n"} {
		for _, pos := range positions {
			for _, ind := range indents {
				for _, b := range bodies {
					for _, wrap := range []string{"line", "block", "opener"} {
						var comment string
						switch wrap {
						case "line":
							comment = ind + b + "\n"
						case "block":
							comment = "/*\n" + ind + b + "\n*/\n"
						case "opener":
							// The directive shares the line with "/*", which
							// formatDocComment then moves onto its own line.
							comment = "/*" + ind + b + "\nprose\n*/\n"
						}
						var src string
						switch pos {
						case "doc":
							src = "package tr\n\n" + imp + comment + "func F() {}\n"
						case "floating":
							src = "package tr\n\n" + imp + comment + "\nfunc F() {}\n"
						case "inline":
							src = "package tr\n\n" + imp + "func F() {\n" + comment + "}\n"
						}
						res, err := Transpile(src, "gno", "tr.gno")
						if err != nil {
							continue // not every shape is valid Gno
						}
						assertNoLiveDirective(t, res.Translated, src)
					}
				}
			}
		}
	}
}

// assertNoLiveDirective re-reads generated text the way the toolchain does.
func assertNoLiveDirective(t *testing.T, out, src string) {
	t.Helper()

	// The transpiler writes its own //go:build and //line; everything the
	// toolchain should act on ends with that header.
	header, body, ok := strings.Cut(out, "//line tr.gno:1:1\n")
	if !ok {
		t.Fatalf("expected the transpiler's //line header in:\n%s", out)
	}
	require.Equal(t, 1, strings.Count(header, "//go:build"),
		"header must carry exactly one build constraint")

	// `go generate` never parses: it scans raw lines for the prefix at column 1.
	for line := range strings.SplitSeq(body, "\n") {
		require.False(t, strings.HasPrefix(line, "//go:generate"),
			"a directive reached column 1 of the output.\nsource:\n%s\noutput:\n%s", src, out)
	}

	// Everything else is read from comments, so ask go/scanner which spans are
	// comments rather than guessing.
	fset := token.NewFileSet()
	var sc scanner.Scanner
	sc.Init(fset.AddFile("", fset.Base(), len(body)), []byte(body), nil, scanner.ScanComments)
	for {
		_, tok, lit := sc.Scan()
		if tok == token.EOF {
			break
		}
		if tok != token.COMMENT {
			continue
		}
		if lit == directiveMarker {
			// Directive-shaped on purpose -- that is what makes
			// formatDocComment keep the line -- and inert to every tool:
			// "gno" is nobody's tool name. Checked against go build, go vet
			// and go generate.
			continue
		}
		require.False(t, gno.IsDirectiveComment(lit) || isNolintComment(lit) ||
			constraint.IsPlusBuild(lit),
			"a live directive %q survived in the output.\nsource:\n%s", lit, src)
	}
	require.False(t, gosecSuppresses(t, out),
		"a #nosec survived in the output.\nsource:\n%s\noutput:\n%s", src, out)
}

// Neutralizing a LINE comment must not change how go/ast classifies it.
//
// go/printer treats the two classes differently -- formatDocComment extracts
// directives out of a doc group and inserts a separator -- so turning a
// non-directive into a directive adds a line and moves every position after it.
// "//nolint" without a colon, "// nolint:...", and legacy "// +build" are all
// ordinary comments to go/ast even though tools act on them, which is why they
// get a prose marker rather than the directive one.
//
// Block comments are deliberately excluded: there, dropping the classification
// is what *restores* parity, because go/printer expands a directive block in
// doc position (measured: 9 source lines printed as 11, and 9 again once
// neutralized). The line-count tests cover that case directly.
func TestNeutralizingPreservesClassification(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		"//go:generate echo x", "//go:noinline", "//go:build ignore",
		"//line f.gno:9:1", "//export F", "//go:x",
		"//nolint", "//nolint:gosec", "// nolint:gosec", "//nolint // why",
		"// +build ignore", "// +build",
		"// #nosec G404", "//#nosec", "//#nosec:g404", "//gosec:disable G404",
		"// ordinary comment", "// see: the docs",
	} {
		got := neutralizeDirective(text)
		assert.Equal(t, gno.IsDirectiveComment(text), gno.IsDirectiveComment(got),
			"classification changed for %q -> %q", text, got)
	}
}

// End to end: a neutralized comment sharing a doc group with prose must not
// change the file's line count, which is what the classification property buys.
func TestDocGroupLineCountUnchanged(t *testing.T) {
	t.Parallel()

	for name, doc := range map[string]string{
		"bare nolint":   "//nolint\n// prose doc",
		"spaced nolint": "// nolint:gosec\n// prose doc",
		"legacy build":  "// +build ignore\n// prose doc",
		"in code block": "// F:\n//\n//\tx := 1\n//\tnolint:x\n//\ty := 1",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := "package tr\n\nimport (\n\t\"errors\"\n)\n\n" + doc +
				"\nfunc F() error { return errors.New(\"x\") }\n"
			res, err := Transpile(src, "gno", "tr.gno")
			require.NoError(t, err)
			out := transpiledBody(t, res)
			assert.Equal(t, strings.Count(src, "\n"), strings.Count(out, "\n"))
		})
	}
}
