package markdown

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

// TestExtFootnoteMatchesGoldmark renders footnote documents through
// extension.Footnote and ExtFootnote and requires the same HTML.
func TestExtFootnoteMatchesGoldmark(t *testing.T) {
	docs := []string{
		"a[^1]\n\n[^1]: x\n",
		"[^1]: x\n\na[^1] b[^1] c[^1]\n",
		"a[^2] b[^1] c[^2]\n\n[^1]: one\n[^2]: two\n[^3]: unused\n",
		"a[^missing]\n\n[^1]: x\n",
		"a[^1]\n\n[^1]: first\n\n[^1]: second\n",
		"a[^1]\n\n[^1]: b[^2]\n\n[^2]: c[^1]\n",
		"a[^1]\n\n[^1]: x\n\n    second paragraph\n\n    ```\n    code\n    ```\n",
		"a[^1]\n\n[^1]:\n    - item[^2]\n\n[^2]: y\n",
		"a![^1] ![x](/i.png)\n\n[^1]: x\n",
		"> q[^q]\n>\n> [^q]: quoted\n\nb[^q]\n",
		"- a[^l]\n\n  [^l]: in a list\n",
		"a[^A] b[^a]\n\n[^a]: lower\n[^A]: upper\n",
		"a[^\\]] b[^x\\]y]\n\n[^\\]]: e\n[^x\\]y]: f\n",
		"a[^ ] b[^]\n\n[^ ]: blank\n",
		"a[^é] b[^日本]\n\n[^日本]: j\n[^é]: e\n",
		"[^1]: only definitions\n[^2]: here\n",
		"a[^1\n\n[^1]: x\n",
		"[^3]: c\n[^2]: b\n[^1]: a\n\nx[^1][^2][^3][^2][^1]\n",
		"a\nb[^1]\nc [^1]\n\n[^1]: x\n",
		"- a\n\tb[^1]\n\n[^1]: x\n",
		">\ta[^1]\n>\tb[^1]\n\n[^1]: x\n",
		"- a\n  \tb[^1] c[^1]\n\n[^1]: x\n",
	}
	plain := goldmark.New(goldmark.WithExtensions(extension.Footnote))
	ours := goldmark.New(goldmark.WithExtensions(ExtFootnote))
	for _, doc := range docs {
		t.Run(doc, func(t *testing.T) {
			var want, got bytes.Buffer
			require.NoError(t, plain.Convert([]byte(doc), &want))
			require.NoError(t, ours.Convert([]byte(doc), &got))
			require.Equal(t, want.String(), got.String(), "%q", doc)
		})
	}
}

// TestExtFootnoteBangNeedsBracket checks that `!` starts a reference only
// before `[^`, where goldmark also takes `!x^1]`.
func TestExtFootnoteBangNeedsBracket(t *testing.T) {
	var out bytes.Buffer
	m := goldmark.New(goldmark.WithExtensions(ExtFootnote))
	require.NoError(t, m.Convert([]byte("[^1]: d\n\nq!a^1] z\n"), &out))
	require.Equal(t, "<p>q!a^1] z</p>\n", out.String())
}
