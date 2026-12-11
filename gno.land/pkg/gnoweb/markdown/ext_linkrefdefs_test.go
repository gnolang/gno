package markdown

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// TestLinkRefDefsMatchGoldmark renders documents whose paragraphs run past
// linkRefDefWindow lines, mostly definitions on one or two lines, and expects
// the same HTML as goldmark without the guard.
func TestLinkRefDefsMatchGoldmark(t *testing.T) {
	plain := goldmark.New(goldmark.WithExtensions(extension.Table, extension.Footnote))
	guarded := goldmark.New(goldmark.WithExtensions(extension.Table, extension.Footnote, ExtLinkRefDefs))
	defs := []string{"[a]: /x", "[b]: /y \"t\"", "[c]:\n/z", "[d]: /w\n'title'", "  [e]: </p q> (t)"}
	other := []string{"text [a] and [b]", "| h | k |\n| - | - |\n| 1 | 2 |", "> [f]: /f", "- [g]: /g\n\n  [h]: /h", "plain", "[^n]: note", ""}
	docs := []string{
		// A blank line before a list item's definitions makes the list loose.
		"- a\n\n" + strings.Repeat("  [x]: /y\n", 2*linkRefDefWindow) + "- b\n",
		// goldmark keeps the `/x` line as text between two definitions.
		strings.Repeat("[a]: /x\n", 300) + "[a]:\n/x\n\"t\" [c]: /z\nzz\n\n[a] [c]\n",
		// A definition on a window's last line goes on to a line opening with
		// `[`, where the window ends.
		strings.Repeat("[a]: /x\n", linkRefDefWindow-1) + "[b]: /y \"t\n[t\"\n" + strings.Repeat("[c]: /z\n", 3*linkRefDefWindow) + "\n[b] [c]\n",
		strings.Repeat("[a]: /x\n", linkRefDefWindow-1) + "[b]:\n[c]\n" + strings.Repeat("[d]: /z\n", 3*linkRefDefWindow) + "\n[b] [d]\n",
		// Cut at the window's edge, the definition of b parses without its
		// title, and must not keep that reference.
		strings.Repeat("[a]: /x\n", linkRefDefWindow-2) + "[b]: /y\n\"t\nt\"\n" + strings.Repeat("[c]: /z\n", linkRefDefWindow) + "\n[b] [c]\n",
		// A title fills the first window but its last line, so the window ends
		// before the next definition's destination and is read at twice the size.
		"[a]: /x\n\"t\n" + strings.Repeat("t\n", linkRefDefWindow-4) + "t\"\n[b]:\n/y\n" + strings.Repeat("[c]: /z\n", linkRefDefWindow) + "\n[a] [b] [c]\n",
		// A tab that only partly fills a list item's indent leaves padding goldmark puts in the title.
		"- a\n\n  [a]: /x\n\t[b]: /y \"t\"\n  text\n" + strings.Repeat("  more\n", 2*linkRefDefWindow) + "\n[b]\n",
	}
	r := rand.New(rand.NewSource(1))
	for range 200 {
		var sb strings.Builder
		for range 1 + r.Intn(900) {
			if r.Intn(100) < 97 {
				sb.WriteString(defs[r.Intn(len(defs))])
			} else {
				sb.WriteString(other[r.Intn(len(other))])
			}
			sb.WriteByte('\n')
		}
		sb.WriteString("\n[a] [b] [c] [d] [e] [f] [g] [h]\n")
		docs = append(docs, sb.String())
	}
	for i, src := range docs {
		require.Equal(t, renderMarkdownString(t, plain, src), renderMarkdownString(t, guarded, src), "document %d", i)
	}
}

// TestLinkRefDefsPastKeptLine checks that a window's definitions read on into
// the next window when goldmark keeps a line as text between two of them.
// Which definition line goldmark's own removals then show as text differs from
// the whole-paragraph run, so only the last link is checked.
func TestLinkRefDefsPastKeptLine(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("[a]:\n/x\n\"t\" [c]:\n/z\n\"t\"\n")
	for i := range 600 {
		fmt.Fprintf(&sb, "[d%d]:\n/w%d\n", i, i)
	}
	sb.WriteString("\n[d599]\n")
	m := goldmark.New(goldmark.WithExtensions(ExtLinkRefDefs))
	require.Contains(t, renderMarkdownString(t, m, sb.String()), `<a href="/w599">d599</a>`)

	// Each definition opens after the title closing the one before it, so a
	// window can end partway into the line a definition opens on.
	midLine := "[a]:\n/x\n" + strings.Repeat("\"t\" [c]:\n/z\n", 600) + "\"t\" [e]:\n/e\n\n[c] [e]\n"
	require.Contains(t, renderMarkdownString(t, m, midLine), `<a href="/z" title="t">c</a> <a href="/e">e</a>`)
}

// refDefLines runs goldmark's link reference definition transform and records
// the most lines it reads in one call.
type refDefLines struct{ most *int }

func (r refDefLines) Transform(node *ast.Paragraph, reader text.Reader, pc parser.Context) {
	*r.most = max(*r.most, node.Lines().Len())
	parser.LinkReferenceParagraphTransformer.Transform(node, reader, pc)
}

// windowQuote is a blockquote that records the most lines of a paragraph
// inserted into it: linkRefDefWindows inserts there each window it hands
// goldmark's transform.
type windowQuote struct {
	ast.Blockquote
	most *int
}

func (q *windowQuote) InsertBefore(self, v1, insertee ast.Node) {
	if p, ok := insertee.(*ast.Paragraph); ok {
		*q.most = max(*q.most, p.Lines().Len())
	}
	q.Blockquote.InsertBefore(self, v1, insertee)
}

// windowQuoteParser opens a windowQuote where goldmark opens a blockquote.
type windowQuoteParser struct {
	parser.BlockParser
	most *int
}

func (p windowQuoteParser) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	node, state := p.BlockParser.Open(parent, reader, pc)
	if node == nil {
		return nil, state
	}
	return &windowQuote{most: p.most}, state
}

// TestLinkRefDefsLinear checks that each call of goldmark's transform, which
// costs its definitions times its lines, reads a bounded part of a long
// paragraph of definitions: linkRefDefWindows hands it a window at a time, at
// most 2*linkRefDefWindow lines, and goldmark's own call reads at most one
// line. The definitions sit in a quote, which records each window.
func TestLinkRefDefsLinear(t *testing.T) {
	counting := func(t *testing.T, most, window *int) goldmark.Markdown {
		t.Helper()
		// Swapped in place, each keeps goldmark's priority: linkRefDefWindows and
		// linkRefDefRestore run around the transform's.
		transforms := parser.DefaultParagraphTransformers()
		blocks := parser.DefaultBlockParsers()
		swapped := 0
		for i, v := range transforms {
			if v.Value == parser.LinkReferenceParagraphTransformer {
				transforms[i].Value = refDefLines{most}
				swapped++
			}
		}
		for i, v := range blocks {
			if v.Value == parser.NewBlockquoteParser() {
				blocks[i].Value = windowQuoteParser{parser.NewBlockquoteParser(), window}
				swapped++
			}
		}
		require.Equal(t, 2, swapped)
		return goldmark.New(
			goldmark.WithParser(parser.NewParser(
				parser.WithBlockParsers(blocks...),
				parser.WithParagraphTransformers(transforms...),
			)),
			goldmark.WithExtensions(ExtLinkRefDefs),
		)
	}
	for name, gen := range map[string]func(n int) string{
		"definitions": func(n int) string { return strings.Repeat("[a]: /x\n", n) },
		// A definition can start after the title closing the one before it,
		// so no line but the first opens with `[`.
		"mid-line": func(n int) string { return "[a]:\n/x\n" + strings.Repeat("\"t\" [c]:\n/z\n", n) },
		// The title opened on the window's last line closes on a line opening
		// with `[`, past the window: the rest must not reach goldmark whole.
		"split-title": func(n int) string {
			return strings.Repeat("[a]: /x\n", linkRefDefWindow-1) + "[b]: /y \"t\n[t\"\n" + strings.Repeat("[a]: /x\n", n)
		},
		// A definition longer than a window holds none of its window: the
		// window doubles once, not until it reaches the definitions after it.
		"long-title": func(n int) string {
			return "[a]: /x \"t\n" + strings.Repeat("t\n", n/2) + "t\"\n" + strings.Repeat("[b]: /y\n", n/2)
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Per subtest: a render a timeout left running keeps counting.
			var most, window int
			m := counting(t, &most, &window)
			quoted := "> " + strings.ReplaceAll(gen(20000), "\n", "\n> ")
			_, err := convertWithin(t, m, quoted, time.Minute)
			require.NoError(t, err)
			require.Positive(t, window, "linkRefDefWindows handed goldmark no window")
			assert.LessOrEqual(t, window, 2*linkRefDefWindow, "a window held %d lines", window)
			assert.LessOrEqual(t, most, 1, "goldmark's own call read %d lines", most)
		})
	}
}
