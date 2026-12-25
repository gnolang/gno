package gnolang

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	goscanner "go/scanner"
	"go/token"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Directives carry no meaning in Gno, so a submitted package may not declare
// one: an honoring consumer turns the tag into behaviour the submitter
// controls (see adr/pr5978_typecheck_strip_file_goversion.md), and an inert tag
// misleads whoever audits the stored source.
func TestFindDirectiveComment(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		body string
		want bool
	}{
		{"no constraint", "package zz\n\nfunc F() {}\n", false},
		{"go:build", "//go:build go1.22\n\npackage zz\n", true},
		{"go:build ignore", "//go:build ignore\n\npackage zz\n", true},
		{"legacy +build", "// +build linux\n\npackage zz\n", true},
		{"both forms", "//go:build linux\n// +build linux\n\npackage zz\n", true},
		{"after doc comment", "// Package z does things.\n//go:build ignore\n\npackage zz\n", true},
		{"indented", "   //go:build ignore\n\npackage zz\n", true},
		{"crlf line endings", "//go:build ignore\r\n\r\npackage zz\r\n", true},

		// False-positive guards: only the header is a constraint position, so
		// a package that merely mentions the syntax stays valid. A linter or
		// formatter realm written in Gno is exactly such a package.
		{"inside string literal", "package zz\n\nconst s = \"//go:build ignore\"\n", false},
		{"ordinary comment with colon", "package zz\n\n// see: the docs\nfunc F() {}\n", false},
		{"uppercase pseudo-directive", "package zz\n\n//TODO:fix\nfunc F() {}\n", false},
		{"not a constraint comment", "// go:build ignore\n\npackage zz\n", false},
		{"go:embed directive", "//go:embed x.txt\n\npackage zz\n", true},

		// Directives outside the header: pragmas attach to declarations, and a
		// line directive may sit anywhere. All are meaningless to the VM, and
		// //line additionally forges the position reported in a failed tx.
		{"pragma mid-file", "package zz\n\n//go:noinline\nfunc F() {}\n", true},
		{"line directive", "package zz\n\n//line /etc/passwd:99:1\nfunc F() {}\n", true},
		{"cgo export", "package zz\n\n//export F\nfunc F() {}\n", true},
		{"trailing directive", "package zz\n\nvar x = 1 //go:generate rm -rf /\n", true},

		// //nolint is the one allowed directive. Note the pair below: a
		// directive needs a colon, so the bare form is not one and is accepted
		// regardless of the whitelist. Dropping the entry would ban only the
		// targeted form and keep the blanket form, which is the wrong way
		// round. See allowedDirectives.
		{"nolint bare", "package zz\n\n//nolint\nfunc F() {}\n", false},
		{"nolint with linters", "package zz\n\n//nolint:gosec,errcheck\nfunc F() {}\n", false},
		{"nolint with reason", "package zz\n\n//nolint:gosec // why\nfunc F() {}\n", false},
		{"nolint trailing", "package zz\n\nvar x = 1 //nolint:all\n", false},
		{"nolint lookalike is not allowed", "package zz\n\n//nolintfoo:bar\nfunc F() {}\n", true},

		// Go honours the BLOCK form of a line directive anywhere in a file,
		// not only at the start of a line (go/scanner accepts a comment when
		// lit[1] == '*' || offs == lineOffset). A "//"-only guard misses it.
		{"block line directive", "package zz\n\n/*line forged.gno:999:1*/\nfunc F() {}\n", true},
		{"block line mid-line", "package zz\n\nvar x = 1 /*line f.gno:9:1*/\n", true},
		{"block line in header", "/*line f.gno:9:1*/\npackage zz\n", true},
		{"ordinary block comment", "package zz\n\n/* hello */\nfunc F() {}\n", false},
		{"block without trailing space", "package zz\n\n/*linefoo*/\nfunc F() {}\n", false},

		// `go generate` never parses: it scans raw lines for "//go:generate"
		// at column 1 followed by a space or tab (cmd/go isGoGenerate). A
		// command hidden from the token scan inside a raw string or a block
		// comment survives transpilation and still runs, so those must be
		// caught -- and the column and separator rules must match cmd/go, or
		// this over-rejects text `go generate` would ignore.
		{"go:generate in raw string", "package zz\n\nconst s = `\n//go:generate echo x\n`\n", true},
		{"go:generate in block comment", "package zz\n\n/*\n//go:generate echo x\n*/\n", true},
		{"go:generate with tab", "package zz\n\nconst s = `\n//go:generate\techo x\n`\n", true},
		{"indented go:generate in raw string", "package zz\n\nconst s = `\n\t//go:generate echo x\n`\n", false},
		{"go:generate without separator", "package zz\n\nconst s = `\n//go:generateecho x\n`\n", false},

		// go/printer strips the common indentation of a multi-line block
		// comment, and `gno tool transpile` formats with it, so an indented
		// line inside one reaches column 1 of the .go `go generate` reads.
		// TestIndentedGoGenerateMirrorsPrinter pins the blank set against
		// go/format; a raw string is not re-indented (case above).
		{"tab-indented go:generate in block comment", "package zz\n\n/*\n\t//go:generate echo x\n\t*/\nvar X = 1\n", true},
		{"space-indented go:generate in block comment", "package zz\n\n/*\n  //go:generate echo x\n  */\nvar X = 1\n", true},
		{"vt/ff-indented go:generate in block comment", "package zz\n\n/*\n\v\f//go:generate echo x\n*/\nvar X = 1\n", true},
		{"indented go:generate after block text", "package zz\n\n/* a\n\t\t//go:generate echo x\n\t\t*/\nvar X = 1\n", true},
		{"NBSP-indented go:generate in block comment", "package zz\n\n/*\n\u00a0//go:generate echo x\n*/\nvar X = 1\n", false},
		// go/printer keeps this line indented, but commonPrefix can strip '*'
		// (with other lines shaped to match), so the check trims it as well:
		// over-refusing inside a comment costs nothing.
		{"starred go:generate in block comment", "package zz\n\n/*\n * //go:generate echo x\n */\nvar X = 1\n", true},
		{"control byte before go:generate in block comment", "package zz\n\n/*\n\x01//go:generate echo x\n\x01x\n*/\nfunc F() {}\n", true},
		{"CR before go:generate in raw string", "package zz\n\nconst S = `\n\r//go:generate echo x\n`\n", true},
		{"CRLF go:generate in raw string", "package zz\r\n\r\nconst S = `\r\n//go:generate echo x\r\n`\r\n", true},

		// Bypasses of a naive line scan. go/parser honours the constraint in
		// every case below (verified against go1.25.9), so missing one would
		// let a submitter keep a live tag in a stored file.
		{"BOM before constraint", "\ufeff//go:build ignore\n\npackage zz\n", true},
		{"package inside block comment", "/*\npackage zz\n*/\n//go:build ignore\n\npackage zz\n", true},
		{"block comment first", "/* hi */\n//go:build ignore\n\npackage zz\n", true},
		{"no blank line before clause", "//go:build ignore\npackage zz\n", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, got, _ := FindDirectiveComment(tt.body)
			assert.Equal(t, tt.want, got)
		})
	}
}

// The security property, stated executably: if go/parser honours a build
// constraint in a body, FindDirectiveComment must find it. A gap would leave a
// live tag in stored source, which is the whole failure this rule prevents.
//
// Built by combining the fragments that make the predicate hard — a BOM, block
// comments, a "package" line inside one, empty comments — because the bypasses
// found while writing this rule all came from that shape rather than from an
// exotic directive spelling.
func TestNoHonouredConstraintEscapes(t *testing.T) {
	t.Parallel()

	frag := []string{
		"//go:build go1.9", "// +build x", "//line a:1:1", "//go:noinline",
		"\ufeff", "/*", "*/", "package zz", "func F(){}", "\n", " ", "//", "/**/", "\t", "//x",
		"/*line f.gno:9:1*/", "/*line ", "var x = 1",
	}
	r := rand.New(rand.NewSource(7))
	for range 100000 {
		var sb strings.Builder
		for range r.Intn(7) {
			sb.WriteString(frag[r.Intn(len(frag))])
			sb.WriteString("\n")
		}
		body := sb.String()
		fset := token.NewFileSet()
		gof, err := parser.ParseFile(fset, "x.gno", body,
			parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			continue // unparseable files are rejected before the directive check
		}
		_, found, _ := FindDirectiveComment(body)
		if gof.GoVersion != "" && !found {
			t.Fatalf("go/parser honours GoVersion=%q but the predicate missed it in %q",
				gof.GoVersion, body)
		}
		// Same property for line directives, observed through their effect:
		// if any position in the file resolves to a filename other than the
		// one handed to the parser, a line directive was honoured. This is
		// what catches the block form, which carries no GoVersion.
		if !found {
			for _, d := range gof.Decls {
				if got := fset.Position(d.Pos()).Filename; got != "x.gno" {
					t.Fatalf("a line directive remapped positions to %q but the predicate missed it in %q",
						got, body)
				}
			}
		}
	}
}

// isDirectiveText is a copy of the unexported go/ast.isDirective, so it owes a
// fidelity check: too narrow and a directive Go honours slips through into
// stored source, too broad and legitimate packages stop deploying.
//
// go/ast.isDirective is unexported but observable — CommentGroup.Text() drops
// directives — so compare against that. If a future Go release changes the
// rule, this test fails, which is the intent: the copy is pinned deliberately
// (a consensus rule must not shift under a toolchain upgrade), and following a
// change should be a decision rather than a silent drift.
func TestIsDirectiveTextMirrorsGo(t *testing.T) {
	t.Parallel()

	goSaysDirective := func(text string) bool {
		cg := &ast.CommentGroup{List: []*ast.Comment{
			{Text: "//" + text}, {Text: "//sentinel"},
		}}
		return cg.Text() == "sentinel\n" // the candidate line was dropped
	}

	cases := []string{
		"go:build x", "go:generate ls", "go:noinline", "go:embed f", "line f:1:1",
		"line ", "extern x", "export F", "go:", ":", "a:b", "1:2", "A:b", "a:B",
		" a:b", "a :b", "a: b", "see: docs", "TODO:fix", "nolint:all", "go:build",
		"lineX f", "exportF", "extern", "export", "line", "go1:x", "go_:x", "ab0:9",
		"x", "://", "a::b",
	}
	alphabet := []rune("ab:9 -_/\tAZ.")
	r := rand.New(rand.NewSource(1))
	for range 20000 {
		var sb strings.Builder
		for range r.Intn(8) {
			sb.WriteRune(alphabet[r.Intn(len(alphabet))])
		}
		cases = append(cases, sb.String())
	}

	for _, c := range cases {
		// An empty or whitespace-only comment is indistinguishable from a
		// dropped one via Text(), so it cannot be compared this way.
		if strings.TrimSpace(c) == "" {
			continue
		}
		assert.Equal(t, goSaysDirective(c), isDirectiveText(c),
			"disagrees with go/ast.isDirective on %q", c)
	}
}

// TestIndentedGoGenerateMirrorsPrinter pins the block-comment check against
// go/printer, which `gno tool transpile` formats with (format.Node): every file
// whose formatted output holds a column-1 go:generate line -- the one
// `go generate` would run -- must be refused. A miss here is a command that
// passes validation and runs after transpiling.
func TestIndentedGoGenerateMirrorsPrinter(t *testing.T) {
	t.Parallel()

	// Every byte go/printer's commonPrefix may strip (<= ' ', and '*'), each
	// alone and paired, plus Unicode spaces it must leave alone.
	var blanks []string
	for c := 1; c <= ' '; c++ {
		if c == '\n' {
			continue
		}
		blanks = append(blanks, string(rune(c)), string(rune(c))+"*", "*"+string(rune(c)), string(rune(c))+" ")
	}
	blanks = append(blanks, "", "*", "**", " * ", "\t*\t", "\u00a0", "\u2003", "\u3000")
	shapes := []string{
		"/*\n%[1]s//go:generate echo x\n%[1]s*/",
		"/*\n%[1]s//go:generate echo x\n%[1]sx\n*/",
		"/*\n%[1]s//go:generate echo x\n*/",
		"/* a\n%[1]s//go:generate echo x\n%[1]s*/",
		"/*\n%[1]sb\n%[1]s//go:generate echo x\n%[1]s*/",
		"/*\n%[1]s * //go:generate echo x\n%[1]s */",
		// The first line, after the opener. In doc position go/printer's
		// formatDocComment re-emits a multi-line block that is not all stars
		// as "/*\n" + text + "*/", unindented, so first-line text moves to
		// column 1 of its own line.
		"/*%[1]s//go:generate echo x\n\n*/",
		"/*%[1]s//go:generate echo x\nok\n*/",
		"/*%[1]s//go:generate echo x\n%[1]sok\n%[1]s*/",
		"/* a\n\n%[1]s//go:generate echo x\n*/",
		// go/scanner strips CR from raw strings, and go/printer prints what
		// is left, so a CR can sit between a newline and the prefix.
		"var S = `\n%[1]s//go:generate echo x\n`",
	}
	for _, shape := range shapes {
		for _, blank := range blanks {
			for _, where := range []string{"top", "pkgdoc", "func"} {
				decl := fmt.Sprintf(shape, blank)
				var src string
				switch {
				case where == "top":
					src = "package zz\n\n" + decl + "\nvar X = 1\n"
				case where == "pkgdoc" && strings.HasPrefix(decl, "/*"):
					src = decl + "\npackage zz\n"
				case where == "pkgdoc":
					continue
				default:
					src = "package zz\n\nfunc F() {\n\t" + decl + "\n\t_ = 0\n}\n"
				}
				out, err := format.Source([]byte(src))
				if err != nil {
					continue // not a file the transpiler could emit
				}
				runs := slices.ContainsFunc(strings.Split(string(out), "\n"), isGoGenerateLine)
				_, found, _ := FindDirectiveComment(src)
				if runs && !found {
					t.Errorf("go generate would run %q (formatted %q), but the scan accepts it", src, out)
				}
			}
		}
	}
}

// The scan walks to EOF on every .gno file of every submitted package, so a
// scanner that failed to advance would be an unbounded loop on the AddPackage
// path rather than a cosmetic bug. Malformed input reaches it: validation runs
// on attacker-supplied bytes.
func TestFindDirectiveComment_Terminates(t *testing.T) {
	t.Parallel()

	bodies := map[string]string{
		"unterminated block comment": "/* never closed\n//go:noinline\npackage zz\n",
		"unterminated string":        "package zz\nvar s = \"unclosed\n",
		"illegal bytes":              "package zz\n\x00\x01\xff\xfe\n",
		"lone slash":                 "/",
		"lone slash star":            "/*",
		"empty":                      "",
		"invalid utf8 in comment":    "package zz\n// \xff\xfe\xfd\n",
		"many comments":              strings.Repeat("//c\n", 50000) + "package zz\n",
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			done := make(chan struct{})
			go func() { defer close(done); FindDirectiveComment(body) }()
			select {
			case <-done:
			case <-time.After(30 * time.Second):
				t.Fatal("FindDirectiveComment did not terminate")
			}
		})
	}
}

func validateBody(t *testing.T, mptype MemPackageType, pkgPath, body string) error {
	t.Helper()
	return validateBodyWith(t, mptype, pkgPath, body, ValidateOptions{})
}

func validateBodyWith(t *testing.T, mptype MemPackageType, pkgPath, body string, opts ValidateOptions) error {
	t.Helper()
	name := pkgPath[strings.LastIndex(pkgPath, "/")+1:]
	return ValidateMemPackageAnyWith(&std.MemPackage{
		Type:  mptype,
		Name:  name,
		Path:  pkgPath,
		Files: []*std.MemFile{{Name: "z.gno", Body: body}},
	}, opts)
}

func TestValidateMemPackage_Directives(t *testing.T) {
	t.Parallel()

	const userPath = "gno.land/p/demo/zz"

	t.Run("user package with a constraint is rejected", func(t *testing.T) {
		t.Parallel()

		// Guard: the same package without the tag must validate, so a failure
		// below cannot be misread as the package being invalid for some other
		// reason.
		require.NoError(t, validateBody(t, MPUserProd, userPath, "package zz\nfunc F() {}\n"))

		for _, body := range []string{
			"//go:build go1.22\n\npackage zz\nfunc F() {}\n",
			"//go:build ignore\n\npackage zz\nfunc F() {}\n",
			"// +build linux\n\npackage zz\nfunc F() {}\n",
		} {
			err := validateBody(t, MPUserProd, userPath, body)
			assert.ErrorContains(t, err, "directives are not supported",
				"a submitted package must not carry a build constraint: %q", body)
		}
	})

	t.Run("every user type is covered", func(t *testing.T) {
		t.Parallel()

		// Test files are stored on chain too (in the #allbutprod sibling) and
		// are just as submitter-controlled as production files.
		const body = "//go:build ignore\n\npackage zz\nfunc F() {}\n"
		for _, mptype := range []MemPackageType{MPUserAll, MPUserProd, MPUserTest} {
			err := validateBody(t, mptype, userPath, body)
			assert.ErrorContains(t, err, "directives are not supported",
				"type %v must reject build constraints", mptype)
		}

		// MPUserIntegration is the fourth IsUserlib type; its path must carry
		// the "_test" suffix (see MemPackageType.Validate).
		err := validateBody(t, MPUserIntegration, userPath+"_test",
			"//go:build ignore\n\npackage zz_test\nfunc F() {}\n")
		assert.ErrorContains(t, err, "directives are not supported",
			"type %v must reject build constraints", MPUserIntegration)
	})

	t.Run("a tagged file anywhere in the package is found", func(t *testing.T) {
		t.Parallel()

		// Every file is checked, not just the first, and the error names the
		// offending one so the author knows which to fix.
		err := ValidateMemPackageAny(&std.MemPackage{
			Type: MPUserProd,
			Name: "zz",
			Path: userPath,
			Files: []*std.MemFile{
				{Name: "a.gno", Body: "package zz\nfunc A() {}\n"},
				{Name: "b.gno", Body: "//go:build ignore\n\npackage zz\nfunc B() {}\n"},
			},
		})
		assert.ErrorContains(t, err, "directives are not supported")
		assert.ErrorContains(t, err, `"b.gno"`, "the error must name the tagged file")
		assert.NotContains(t, fmt.Sprint(err), "a.gno", "the clean file must not be blamed")
	})

	t.Run("the rejection is not followed by a spurious name error", func(t *testing.T) {
		t.Parallel()

		// The tagged file is skipped before it is parsed, so it never declares
		// its package name; reporting that miss as well would send the author
		// looking for a second, nonexistent problem.
		err := validateBody(t, MPUserProd, userPath, "//go:noinline\npackage zz\nfunc F() {}\n")
		assert.ErrorContains(t, err, "directives are not supported")
		assert.NotContains(t, fmt.Sprint(err), "not found in files")
	})

	t.Run("nolint is allowed", func(t *testing.T) {
		t.Parallel()

		assert.NoError(t, validateBody(t, MPUserProd, userPath,
			"package zz\n\n//nolint:gosec\nfunc F() {}\n"))
	})

	t.Run("a directive cannot rewrite its own error", func(t *testing.T) {
		t.Parallel()

		// The check runs before the file is parsed: a line directive rewrites
		// the positions go/parser reports, so parsing first would let a
		// rejected file choose the filename and line printed in its own error.
		err := validateBody(t, MPUserProd, userPath, "//line /etc/passwd:999:1\npackag zz\n")
		assert.ErrorContains(t, err, "directives are not supported")
		assert.NotContains(t, fmt.Sprint(err), "/etc/passwd",
			"the error must not carry the forged path")
	})

	t.Run("control bytes in a directive are escaped", func(t *testing.T) {
		t.Parallel()

		// The directive name is submitted text, and the error reaches a
		// terminal (gno lint) and a transaction result.
		err := validateBody(t, MPUserProd, userPath,
			"package zz\n\n//a:b\x1b[2J\x07evil\nfunc F() {}\n")
		require.Error(t, err)
		assert.NotContains(t, fmt.Sprint(err), "\x1b", "escape byte must not be echoed raw")
		assert.NotContains(t, fmt.Sprint(err), "\x07", "bell byte must not be echoed raw")
	})

	t.Run("non-ASCII in a directive is escaped", func(t *testing.T) {
		t.Parallel()

		// %q would print a rune raw or escaped depending on the toolchain's
		// unicode.IsPrint tables, so two validators could word the same
		// rejection differently. %+q escapes every non-ASCII rune.
		err := validateBody(t, MPUserProd, userPath,
			"package zz\n\n//a:b\u00e9\U0001FAE8\nfunc F() {}\n")
		require.Error(t, err)
		assert.Contains(t, fmt.Sprint(err), `\u00e9\U0001fae8`)
	})

	t.Run("a go:generate hidden in a raw string is rejected", func(t *testing.T) {
		t.Parallel()

		// Verified end to end before this was closed: the package validated,
		// `gno tool transpile` kept the line at column 1 of the generated .go,
		// and `go generate -tags gno -n` printed its command.
		err := validateBody(t, MPUserProd, userPath,
			"package zz\n\nconst doc = `\n//go:generate echo PWNED\n`\n")
		assert.ErrorContains(t, err, "directives are not supported")
	})

	t.Run("AlreadyOnChain waives the directive rule only", func(t *testing.T) {
		t.Parallel()

		// A genesis replay re-delivers deploys the chain already admitted; see
		// ValidateOptions and the keeper's TestDirectiveRuleWaivedOnGenesisReplay.
		replay := ValidateOptions{AlreadyOnChain: true}
		const tagged = "//go:build go1.99\n\npackage zz\nfunc F() {}\n"
		assert.ErrorContains(t, validateBody(t, MPUserProd, userPath, tagged), "directives are not supported")
		assert.NoError(t, validateBodyWith(t, MPUserProd, userPath, tagged, replay))
		assert.NoError(t, ValidateMemPackageWith(&std.MemPackage{
			Type: MPUserProd, Name: "zz", Path: userPath,
			Files: []*std.MemFile{{Name: "z.gno", Body: tagged}},
		}, replay), "the prod-only entry point takes the option too")

		// Everything that decides what the package is still runs.
		assert.Error(t, validateBodyWith(t, MPUserProd, userPath, "//go:build go1.99\n\npackage other\nfunc F() {}\n", replay),
			"a wrong package name must still be refused")
		assert.Error(t, validateBodyWith(t, MPUserProd, userPath, "//go:build go1.99\n\npackag zz\n", replay),
			"an unparseable file must still be refused")
	})

	t.Run("stdlibs are not affected", func(t *testing.T) {
		t.Parallel()

		// Stdlibs ship with the node binary rather than being submitted, and
		// the VM filetest suite pins that constraints are inert
		// (gnovm/tests/files/build0.gno, extern/ct).
		err := validateBody(t, MPStdlibProd, "strings", "//go:build ignore\n\npackage strings\nfunc F() {}\n")
		assert.NoError(t, err)
	})
}

// The verdict must not depend on the Go release that built the node, and
// go/scanner's does for a non-ASCII rune outside comments and literals: a letter
// for one release can be an error for another. No release so far takes
// U+0378 (unassigned) or U+00D7 (a sign) for a letter, and every one takes
// U+00E9 for one, so the rule treating them alike shows on one release that it
// asks none.
func TestDirectiveRuleIgnoresUnicodeTables(t *testing.T) {
	t.Parallel()

	for _, r := range []string{"\u0378", "\u00d7", "\u00e9"} {
		t.Run(fmt.Sprintf("%+q", r), func(t *testing.T) {
			t.Parallel()

			clean := "package zz\n\nvar x" + r + " = 1\n"
			require.NoError(t, validateBody(t, MPUserProd, "gno.land/p/demo/zz", clean),
				"the rune is no reason for the directive rule to refuse the file")

			for _, directive := range []string{"//go:noinline\n", "/*line f.gno:9:1*/\n", "// +build x\n"} {
				d, ok, err := FindDirectiveComment(clean + directive)
				require.NoError(t, err)
				assert.True(t, ok, "%q after the rune must be found", directive)
				assert.True(t, strings.HasPrefix(directive, d), "got %q", d)
			}
		})
	}
}

// A byte no Go release accepts is refused by the rule itself, wherever it is,
// but a directive in the same file is what gets reported.
func TestBadByteIsRefused(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{"\x80", "\x00", "\ufeff"} {
		for _, format := range []string{
			"// %s\npackage zz\n",
			"/* %s */\npackage zz\n",
			"package zz\n\n// %s\nvar x = 1\n",
			"package zz\n\nvar s = `%s`\n",
			"package zz\n\nvar x = 1 %s\n",
		} {
			body := fmt.Sprintf(format, bad)
			_, ok, err := FindDirectiveComment(body)
			assert.False(t, ok, "%q", body)
			require.ErrorIs(t, err, errCannotScan, "%q", body)
			assert.ErrorIs(t, validateBody(t, MPUserProd, "gno.land/p/demo/zz", body), errCannotScan, "%q", body)

			d, ok, err := FindDirectiveComment(body + "//go:noinline\n")
			require.NoError(t, err, "%q", body)
			assert.True(t, ok, "%q", body)
			assert.Equal(t, "//go:noinline", d)
		}
	}

	_, ok, err := FindDirectiveComment("\ufeffpackage zz\n")
	assert.False(t, ok)
	assert.NoError(t, err, "a leading byte order mark is valid")
}

func TestInvalidEscapeIsRefused(t *testing.T) {
	t.Parallel()

	const pkgPath = "gno.land/p/demo/zz"
	for _, lit := range []string{`"\q"`, `"\x!"`, `"\'"`, `'\"'`, `"\400"`, `"\ud800"`} {
		body := "package zz\n\nvar x = " + lit + "\n"
		_, ok, err := FindDirectiveComment(body)
		assert.False(t, ok, "%q", body)
		require.ErrorIs(t, err, errCannotScan, "%q", body)
		assert.ErrorIs(t, validateBody(t, MPUserProd, pkgPath, body), errCannotScan, "%q", body)
	}
	for _, lit := range []string{`"\a\\\"\x41\101\u00e9\U0001fae8"`, `'\''`, `'\\'`} {
		body := "package zz\n\nvar x = " + lit + "\n"
		assert.NoError(t, validateBody(t, MPUserProd, pkgPath, body), "%q", body)

		_, ok, err := FindDirectiveComment(body + "//go:noinline\n")
		require.NoError(t, err, "%q", body)
		assert.True(t, ok, "the scan must find the end of %s", lit)
	}
}

func TestUnterminatedFileIsRefused(t *testing.T) {
	t.Parallel()

	for _, tail := range []string{"var s = \"a\n", "var s = \"a", "var s = \"a\\\n\"", "var r = 'a\n", "var s = `a\n", "/* a\n"} {
		// What follows an open token may be code or not, so the file is refused.
		body := "package zz\n" + tail
		_, ok, err := FindDirectiveComment(body)
		assert.False(t, ok, "%q", body)
		require.ErrorIs(t, err, errCannotScan, "%q", body)
		assert.ErrorIs(t, validateBody(t, MPUserProd, "gno.land/p/demo/zz", body), errCannotScan, "%q", body)
	}

	d, ok, _ := FindDirectiveComment("package zz\n/*line f.gno:9:1")
	assert.True(t, ok, "a directive in a comment that never ends is still found")
	assert.Equal(t, "/*line", d)
}

// nextComment must find the comments go/scanner finds, malformed files
// included, and refuse no file go/scanner accepts. Random, like the transpiler's
// differential test: the seed is fixed so that a failure reproduces.
func TestNextCommentMirrorsScanner(t *testing.T) {
	t.Parallel()

	pieces := []string{
		"//", "/*", "*/", "/", "*", "\"", "\"", "'", "'", "`", "`", "\\", "\\n", "\\x41", "\n", "\n", "\r", " ",
		"a", "1", "0x", "+", "#", "\x00", "\x80", "\ufeff", "\u00e9", "\u0378", "\u00d7", "go:x", "line f:1:1",
	}
	scan := func(body string) (lits []string, errs int) {
		var sc goscanner.Scanner
		fset := token.NewFileSet()
		sc.Init(fset.AddFile("", fset.Base(), len(body)), []byte(body), nil, goscanner.ScanComments)
		for {
			_, tok, lit := sc.Scan()
			switch tok {
			case token.EOF:
				return lits, sc.ErrorCount
			case token.COMMENT:
				// go/scanner keeps the CR of a "*\r/", which would close the comment.
				lits = append(lits, strings.ReplaceAll(lit, "\r", ""))
			}
		}
	}

	r := rand.New(rand.NewSource(6078))
	withComments := 0
	for range 200000 {
		var b strings.Builder
		for n := r.Intn(14); n >= 0; n-- {
			b.WriteString(pieces[r.Intn(len(pieces))])
		}
		body := b.String()

		want, errs := scan(body)
		var got []string
		lit, end, err := nextComment(body, 0)
		for err == nil && lit != "" {
			got = append(got, lit)
			lit, end, err = nextComment(body, end)
		}
		if err != nil {
			require.NotZero(t, errs, "%q is refused, but go/scanner accepts it", body)
			// go/scanner may resume on the next line, nextComment does not.
			require.True(t, len(got) <= len(want) && slices.Equal(want[:len(got)], got),
				"%q: go/scanner finds %q, nextComment %q", body, want, got)
			continue
		}
		require.Equal(t, want, got, "%q", body)
		if len(got) > 0 {
			withComments++
		}
	}
	require.Greater(t, withComments, 10000, "the generator no longer exercises comments")
}
