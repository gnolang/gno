package markdown

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark"
)

// nestedLink is an inline link whose destination nests depth parentheses.
func nestedLink(depth int) string {
	return "[a](" + strings.Repeat("(", depth) + "x" + strings.Repeat(")", depth) + ")\n"
}

// TestExtLabelValueRejectsLinkDestinations renders inline links whose
// destination CommonMark rejects and goldmark alone accepts.
func TestExtLabelValueRejectsLinkDestinations(t *testing.T) {
	plain, ours := goldmark.New(), goldmark.New(goldmark.WithExtensions(ExtLabelValue))
	for src, want := range map[string]string{
		"[a](<b<c>)\n":            "<p>[a](&lt;b<!-- raw HTML omitted -->)</p>\n",
		"[a](\n<b<c>)\n":          "<p>[a](\n&lt;b<!-- raw HTML omitted -->)</p>\n",
		"[a](<b<c>)\n\n[a]: /u\n": "<p><a href=\"/u\">a</a>(&lt;b<!-- raw HTML omitted -->)</p>\n",
		nestedLink(33):            "<p>" + strings.TrimSpace(nestedLink(33)) + "</p>\n",
	} {
		assert.NotEqual(t, want, renderMarkdownString(t, plain, src), "goldmark alone renders %q as CommonMark does", src)
		assert.Equal(t, want, renderMarkdownString(t, ours, src), "%q", src)
	}
}

// TestExtLabelValueRendersRandomLinksAsGoldmark renders seeded random
// bracket-heavy documents with and without the extension and expects the
// same HTML, so a goldmark update that changes which destinations it accepts
// fails here. Each document holds at most one '<' a line and 32 '(' in all,
// which rules out the two destinations the extension rejects.
func TestExtLabelValueRendersRandomLinksAsGoldmark(t *testing.T) {
	pieces := []string{"[", "]", "(", ")", "(((", ")))", "<", ">", " ", "\t", "\n", "\\", "!", "a", "\"", "'", "`", "*", "](", "](<", "[a]: /u\n", "- ", "> "}
	// NewParser, as in production: goldmark's own fenced-code parser panics
	// on some tab and backtick lines.
	plain := goldmark.New(goldmark.WithParser(NewParser()))
	ours := goldmark.New(goldmark.WithParser(NewParser()), goldmark.WithExtensions(ExtLabelValue))
	rejected := func(src string) bool {
		if strings.Count(src, "(") > maxLinkDestinationParens {
			return true
		}
		for line := range strings.SplitSeq(src, "\n") {
			if strings.Count(line, "<") > 1 {
				return true
			}
		}
		return false
	}
	rng := rand.New(rand.NewPCG(1, 2))
	tested := 0
	for range 20000 {
		var src strings.Builder
		for range 4 + rng.IntN(40) {
			src.WriteString(pieces[rng.IntN(len(pieces))])
		}
		if rejected(src.String()) {
			continue
		}
		tested++
		want := renderMarkdownString(t, plain, src.String())
		require.Equal(t, want, renderMarkdownString(t, ours, src.String()), "%q", src.String())
	}
	require.Greater(t, tested, 10000)
}

// TestForeignLinkDestinationParseIsNotQuadratic renders a <gno-foreign> body
// holding one line of n unclosed inline links, then of 4n.
func TestForeignLinkDestinationParseIsNotQuadratic(t *testing.T) {
	for _, link := range []string{"[b](<y ", "[b](y"} {
		assertLinear(t, newProductionLikeMarkdown(), func(n int) string {
			return "<gno-foreign>\n" + strings.Repeat(link, n) + "\n</gno-foreign>\n"
		}, 16000)
	}
}

// TestForeignNestedLabelParseIsNotQuadratic renders a <gno-foreign> body of n
// nested labels around 256n lines, then of 4n. Past 998 open brackets goldmark
// stops resolving labels, so 4n stays under that. n and 4n are multiples of 32,
// so both leave 32 labels open around the body.
func TestForeignNestedLabelParseIsNotQuadratic(t *testing.T) {
	assertLinear(t, newProductionLikeMarkdown(), func(n int) string {
		return "<gno-foreign>\n" + strings.Repeat("[", n) + strings.Repeat("x\n", 256*n) + strings.Repeat("]", n) + "\n</gno-foreign>\n"
	}, 224)
}
