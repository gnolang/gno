package markdown

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// TestLineIndexedReaderValueMatchesBlockReader compares Value with goldmark's
// own for every span of a block whose lines carry padding, as a tab-indented
// list item's lines do.
func TestLineIndexedReaderValueMatchesBlockReader(t *testing.T) {
	source := []byte("ab\n\tcd\n\nef\n  ghi\n")
	lines := text.NewSegments()
	lines.Append(text.NewSegment(0, 3))
	lines.Append(text.NewSegmentPadding(4, 7, 2))
	lines.Append(text.NewSegment(7, 8))
	lines.Append(text.NewSegment(8, 11))
	lines.Append(text.NewSegmentPadding(13, 17, 1))

	want := text.NewBlockReader(source, lines)
	got := lineIndexedReader{Reader: text.NewBlockReader(source, lines), lines: lines}
	for start := 0; start <= len(source); start++ {
		for stop := start; stop <= len(source); stop++ {
			seg := text.NewSegment(start, stop)
			require.Equal(t, string(want.Value(seg)), string(got.Value(seg)), "Value(%d, %d)", start, stop)
		}
	}
}

// TestExtLabelValueRendersAsGoldmark renders link shapes with and without
// the extension and expects the same HTML, unclosed brackets included, which
// goldmark turns back into text when the block closes. It expects the same
// AST too, down to each text node's span: a label fence placed anywhere but
// after its label would split the text goldmark merges around a '[' that
// turns back into text, without changing the HTML.
func TestExtLabelValueRendersAsGoldmark(t *testing.T) {
	render := func(src string, exts ...goldmark.Extender) string {
		m := goldmark.New(goldmark.WithExtensions(exts...))
		doc := m.Parser().Parse(text.NewReader([]byte(src)))
		var out strings.Builder
		require.NoError(t, m.Renderer().Render(&out, []byte(src), doc))
		ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			switch tn, ok := n.(*ast.Text); {
			case !entering:
				out.WriteString(")")
			case ok:
				fmt.Fprintf(&out, "(%d-%d", tn.Segment.Start, tn.Segment.Stop)
			default:
				fmt.Fprintf(&out, "(%v", n.Kind())
			}
			return ast.WalkContinue, nil
		})
		return out.String()
	}
	for _, src := range []string{
		"[a]\n[b] [c\n[a\n\n[a]: /u\n",
		"![a]\n[a][]\n[x][a]\n[a](/v \"t\nu\")\n\n[a]: /u\n",
		"- [a\n\tb]\n\n[a b]: /u\n",
		"[a](<b\\<c>)\n[a](<b)c>)\n[a](<b>)\n",
		"[a](/u) [b] [c](/v)\n",
		nestedLink(32),
		"[a](" + strings.Repeat("\\(", 33) + "x)\n",
		"[a](x \"" + strings.Repeat("(", 33) + "\")\n",
		"[a](x)" + strings.Repeat("(", 34) + "\n",
		strings.Repeat("[0, 1) ", 40) + "[a](/u)\n",
		strings.Repeat("[", 31) + "\n\n[a [b] c](/v)\n",
		"[" + strings.Repeat("[x] ", 40) + "](/u)\n",
		"[" + strings.Repeat("[x][y] ", 40) + "](/u)\n",
		"[" + strings.Repeat("a! ", 40) + "](/u)\n",
		nestedLabel("[", 32),
		strings.Repeat("[", 32) + nestedLabel("[", 32),
		"*a [b* c*](/u) d*\n",
		"[*a [b](/u) c*](/v)\n",
		"![b* [a](/u) *c*](/v) [d](/w)\n",
		"**a [b](/u) c**\n[*d*](/w)\n",
		"[a *b](/u) c*\n",
		"[a*] [b* *c*](/u)\n",
	} {
		want := render(src)
		assert.Contains(t, want, "<a href=", "%q renders no link", src)
		assert.Equal(t, want, render(src, ExtLabelValue), "%q", src)
	}
}

// nestedLabel is an inline link whose text nests depth-1 more labels opened
// with opener.
func nestedLabel(opener string, depth int) string {
	return strings.Repeat(opener, depth) + "a" + strings.Repeat("]", depth) + "(/u)\n"
}

// TestExtLabelValueClosesOpenLabelsAt33 pins what a 33rd open label renders:
// the 32 open ones turn into text, where goldmark alone renders a link or an
// image, and the count restarts, so 32 unclosed openers before the nest make
// it happen twice. A ']' lowers the count by one, so the label "[[x]" leaves
// open and 32 nested ones make 33. Closing them also keeps a link after 400
// unclosed brackets, which goldmark alone stops resolving 998 bytes after the
// first, and lets a mention after them render as a profile link, as it would
// after the block's end.
func TestExtLabelValueClosesOpenLabelsAt33(t *testing.T) {
	plain, ours := goldmark.New(goldmark.WithExtensions(ExtMention)), goldmark.New(goldmark.WithExtensions(ExtMention, ExtLabelValue))
	cases := map[string]string{
		strings.Repeat("[x ", 400) + "[a](/u)\n": "<p>" + strings.Repeat("[x ", 400) + "<a href=\"/u\">a</a></p>\n",
		strings.Repeat("[", 33) + "x] @alice\n":  "<p>" + strings.Repeat("[", 33) + "x] <a href=\"/u/alice\">@alice</a></p>\n",
	}
	for _, opener := range []string{"[", "!["} {
		for _, src := range []string{nestedLabel(opener, 33), strings.Repeat(opener, 32) + nestedLabel(opener, 33), "[[x]" + nestedLabel(opener, 32)} {
			cases[src] = "<p>" + strings.TrimSpace(src) + "</p>\n"
		}
	}
	for src, want := range cases {
		assert.NotEqual(t, want, renderMarkdownString(t, plain, src), "goldmark alone renders %q so", src)
		assert.Equal(t, want, renderMarkdownString(t, ours, src), "%q", src)
	}
}

// TestForeignLabelParagraphParseIsNotQuadratic renders a <gno-foreign> body of
// n shortcut link lines, then of 4n.
func TestForeignLabelParagraphParseIsNotQuadratic(t *testing.T) {
	assertLinear(t, newProductionLikeMarkdown(), func(n int) string {
		return "<gno-foreign>\n" + strings.Repeat("[a]\n", n) + "</gno-foreign>\n"
	}, 16000)
}

// labelWalk wraps the link parser and adds up, at each ']' that makes a link,
// the nodes goldmark's ProcessDelimiters steps over from the last delimiter
// back to the label's bottom, the last delimiter when the label opened
// (parser/delimiter.go:163-170; ClearDelimiters walks the same nodes again).
// It also records the most fences, zero-length delimiters that neither open
// nor close, on goldmark's delimiter stack after a label opens.
type labelWalk struct {
	parser.InlineParser
	bottoms   []*parser.Delimiter
	steps     int
	maxFences int
}

func (w *labelWalk) SetParserOption(c *parser.Config) {
	for i, v := range c.InlineParsers {
		if ip, ok := v.Value.(lineIndexedParser); ok {
			w.InlineParser = ip.InlineParser
			c.InlineParsers[i].Value = lineIndexedParser{InlineParser: w}
		}
	}
}

func (w *labelWalk) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	if line, _ := block.PeekLine(); line[0] != ']' {
		n := w.InlineParser.Parse(parent, block, pc)
		if n != nil {
			w.bottoms = append(w.bottoms, pc.LastDelimiter())
			fences := 0
			for d := pc.LastDelimiter(); d != nil; d = d.PreviousDelimiter {
				if !d.CanOpen && !d.CanClose && d.Length == 0 {
					fences++
				}
			}
			w.maxFences = max(w.maxFences, fences)
		}
		return n
	}
	steps := 0
	if len(w.bottoms) > 0 && pc.IsInLinkLabel() {
		bottom := w.bottoms[len(w.bottoms)-1]
		w.bottoms = w.bottoms[:len(w.bottoms)-1]
		if last := pc.LastDelimiter(); last != nil && last != bottom {
			for c := last.PreviousSibling(); c != nil && c != ast.Node(bottom); c = c.PreviousSibling() {
				steps++
			}
		}
	}
	n := w.InlineParser.Parse(parent, block, pc)
	switch n.(type) {
	case *ast.Link, *ast.Image:
		w.steps += steps
	}
	return n
}

func (w *labelWalk) CloseBlock(parent ast.Node, block text.Reader, pc parser.Context) {
	w.bottoms = nil
	w.InlineParser.(parser.CloseBlocker).CloseBlock(parent, block, pc)
}

func walkLabels(t *testing.T, src string) *labelWalk {
	t.Helper()
	w := &labelWalk{}
	m := goldmark.New(goldmark.WithParser(NewParser()), goldmark.WithExtensions(extension.Strikethrough, ExtEmphasis, ExtLabelValue))
	m.Parser().AddOptions(w)
	require.NotNil(t, w.InlineParser, "no lineIndexedParser to wrap")
	renderMarkdownString(t, m, src)
	return w
}

// TestExtLabelValueLinkWalkStopsAtLabel closes 999 links around a pending
// '*', '_' or '~' after a paragraph of 1000 lines, then of 4000, and expects
// goldmark to walk back over as many nodes: no more than the label holds.
func TestExtLabelValueLinkWalkStopsAtLabel(t *testing.T) {
	for _, tc := range []struct{ before, link string }{
		{"a", "[a*](/u)"},
		{"a", "[a_](/u)"},
		{"a", "[a~](/u)"},
		{"a", "![a*](/u)"},
		{"a", "[a*][r]"},
		{"a", "[[a*](/u)](/v)"},
		{"a", "![b* [a](/u)](/v)"},
		{"a* ", "[a*](/u)"}, // a delimiter before the labels, their bottom
	} {
		src := func(lines int) string {
			return tc.before + strings.Repeat("x\n", lines) + strings.Repeat(tc.link, 999) + "\n\n[r]: /u\n"
		}
		small, large := walkLabels(t, src(1000)).steps, walkLabels(t, src(4000)).steps
		assert.Equal(t, small, large, "%q after %q: %d nodes walked after 1000 lines, %d after 4000", tc.link, tc.before, small, large)
	}
}

// TestExtLabelValueDropsFences closes 100 links, then opens 3300 labels in
// the same block, and expects no more fences on goldmark's delimiter stack
// than labels open: a fence left behind by a ']' or by a 33rd label would be
// walked by every unmatched delimiter at the end of the block.
func TestExtLabelValueDropsFences(t *testing.T) {
	src := strings.Repeat("[a*](/u)", 100) + strings.Repeat("[a*", 3300) + "\n"
	assert.Equal(t, maxOpenLinkLabels, walkLabels(t, src).maxFences)
}
