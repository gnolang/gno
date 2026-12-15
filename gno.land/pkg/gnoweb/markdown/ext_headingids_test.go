package markdown

import (
	"bytes"
	"go/doc"
	"math/rand"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// requireSameHeadings parses src with want and with got, and expects the same
// headings, attributes and HTML.
func requireSameHeadings(t *testing.T, want, got goldmark.Markdown, src []byte) {
	t.Helper()
	headings := func(m goldmark.Markdown) (string, []string, [][]ast.Attribute) {
		doc := m.Parser().Parse(text.NewReader(src))
		var lines []string
		var attrs [][]ast.Attribute
		ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if h, ok := n.(*ast.Heading); ok && entering {
				lines = append(lines, string(h.Lines().Value(src)))
				attrs = append(attrs, h.Attributes())
			}
			return ast.WalkContinue, nil
		})
		var html bytes.Buffer
		require.NoError(t, m.Renderer().Render(&html, src, doc))
		return html.String(), lines, attrs
	}
	wantHTML, wantLines, wantAttrs := headings(want)
	gotHTML, gotLines, gotAttrs := headings(got)
	require.Equal(t, wantLines, gotLines, "%q", src)
	require.Equal(t, wantAttrs, gotAttrs, "%q", src)
	require.Equal(t, wantHTML, gotHTML, "%q", src)
}

// TestDocHeadingIDsMatchGoldmark expects goldmark's parser.WithAttribute
// headings for every line ending in `{#id}`, and for every heading go/doc
// writes.
func TestDocHeadingIDsMatchGoldmark(t *testing.T) {
	want := goldmark.New(goldmark.WithParserOptions(parser.WithAttribute()))
	got := goldmark.New(goldmark.WithExtensions(ExtDocHeadingIDs))
	shapes := []string{
		"# %s\n",
		"# %s\nx\n",
		"# %s \t\r\nx\n",
		"## %s ##\n", // before a closing sequence: never read
		"# h # %s\n",
		"#\t%s\n",
		"> # %s\n",
		"- # %s\n",
	}
	check := func(line string) {
		for _, shape := range shapes {
			requireSameHeadings(t, want, got, []byte(strings.Replace(shape, "%s", line, 1)))
		}
	}

	for _, line := range []string{
		"h {#hdr-Title}", "h {#a.b:c-d_e}", "h {#}", "{#a}", "h{#a}", "a#{#b}", "# {#a}",
		"h \\{#a}", "h \\\\{#a}", "h \\\\\\{#a}", "h \xff {#a}", "h {#a\xff}", "h {#a}}",
		"h {#a} {#b}", "h {#ab", "h {#a", "h {#a b}", "h {k={#a}", "h {.a} {#b}",
		"", "###", "\\{#a}", "h\xff{#a}", "h {a={a={a={#b}",
	} {
		check(line)
	}

	tokens := []string{"{", "}", "[", "]", "\"", "=", ",", " ", "#", ".", "a", "1", "\\", "-",
		"class", "{a=", ".c ", "{#", "\t", "\xff", "é"}
	idBytes := "aZ09_-:.\xff"
	rng := rand.New(rand.NewSource(1))
	for range 4000 {
		var b strings.Builder
		for range rng.Intn(12) {
			b.WriteString(tokens[rng.Intn(len(tokens))])
		}
		heading := b.String()
		b.WriteString(" {#")
		for range rng.Intn(6) {
			b.WriteByte(idBytes[rng.Intn(len(idBytes))])
		}
		b.WriteString("}")
		check(b.String())
		// go/doc writes the heading of a doc comment, with its own suffix.
		requireSameHeadings(t, want, got, (&doc.Package{}).Markdown("P.\n\n# "+heading+"\n\nx\n"))
	}
}

// TestDocHeadingIDsReadNoOtherBlock keeps as text an attribute block that
// parser.WithAttribute reads and go/doc never writes.
func TestDocHeadingIDsReadNoOtherBlock(t *testing.T) {
	m := goldmark.New(goldmark.WithExtensions(ExtDocHeadingIDs))
	for src, want := range map[string]string{
		"# h {.a}\n":     "<h1>h {.a}</h1>\n",
		"# h { #a }\n":   "<h1>h { #a }</h1>\n",
		"# h {#a#b}\n":   "<h1>h {#a#b}</h1>\n",
		"h {#a}\n---\n":  "<h2>h {#a}</h2>\n",
		"# h {k={#a}}\n": "<h1>h {k={#a}}</h1>\n",
	} {
		var out bytes.Buffer
		require.NoError(t, m.Convert([]byte(src), &out))
		assert.Equal(t, want, out.String(), "%q", src)
	}
}

// TestDocHeadingIDsLinear parses one heading line of n repetitions before a
// `{#id}` suffix, then of 4n, as a doc comment heading can hold them. On the
// first two, goldmark's attribute step takes 13 to 17 times as long on the
// larger line and past 20ms, so a bound of 10 passes linear time and fails
// goldmark's.
func TestDocHeadingIDsLinear(t *testing.T) {
	m := goldmark.New(goldmark.WithExtensions(ExtDocHeadingIDs))
	for _, c := range []struct {
		open, unit, close string
		n                 int
	}{
		{"", "{a=", "", 2000},     // a nested block per '{'
		{"{", ".a ", "} ", 16000}, // one block of n classes
		{"", "{", "", 32000},      // a '{' per byte: linear in goldmark, guards this scan
	} {
		measure := func(n int) time.Duration {
			src := []byte("### h " + c.open + strings.Repeat(c.unit, n) + c.close + " {#hdr-h}\n")
			best := time.Duration(1<<63 - 1)
			for range 5 {
				runtime.GC()
				start := time.Now()
				m.Parser().Parse(text.NewReader(src))
				best = min(best, time.Since(start))
			}
			return best
		}
		small, large := measure(c.n), measure(4*c.n)
		if large < 20*time.Millisecond {
			continue // below this the ratio is noise; nothing quadratic stays there
		}
		assert.Less(t, large, 10*small, "%q: n=%d took %v, 4n took %v", c.unit, c.n, small, large)
	}
}
