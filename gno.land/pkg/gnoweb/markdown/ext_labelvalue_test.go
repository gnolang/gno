package markdown

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark"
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
// goldmark turns back into text when the block closes.
func TestExtLabelValueRendersAsGoldmark(t *testing.T) {
	render := func(src string, exts ...goldmark.Extender) string {
		var out strings.Builder
		require.NoError(t, goldmark.New(goldmark.WithExtensions(exts...)).Convert([]byte(src), &out))
		return out.String()
	}
	for _, src := range []string{
		"[a]\n[b] [c\n[a\n\n[a]: /u\n",
		"![a]\n[a][]\n[x][a]\n[a](/v \"t\nu\")\n\n[a]: /u\n",
		"- [a\n\tb]\n\n[a b]: /u\n",
		"[a](<b\\<c>)\n[a](<b)c>)\n[a](<b>)\n",
		nestedLink(32),
	} {
		want := render(src)
		assert.Contains(t, want, "<a href=", "%q renders no link", src)
		assert.Equal(t, want, render(src, ExtLabelValue), "%q", src)
	}
}

// TestForeignLabelParagraphParseIsNotQuadratic renders a <gno-foreign> body of
// n shortcut link lines, then of 4n.
func TestForeignLabelParagraphParseIsNotQuadratic(t *testing.T) {
	assertLinear(t, newProductionLikeMarkdown(), func(n int) string {
		return "<gno-foreign>\n" + strings.Repeat("[a]\n", n) + "</gno-foreign>\n"
	}, 16000)
}
