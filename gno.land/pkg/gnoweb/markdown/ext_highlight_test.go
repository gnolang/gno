package markdown

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark"
)

func newTestHighlightMarkdown() goldmark.Markdown {
	formatter := html.New(html.WithClasses(true), html.ClassPrefix("chroma-"))
	return goldmark.New(goldmark.WithExtensions(ExtHighlight(formatter, styles.Get("friendly"))))
}

const goFence = "```go\nx := 1\n```\n"

// A tag joins the list only once its lexer is measured to take at most one
// timed-out match per token: yaml, for one, takes two.
func TestExtHighlight_HighlightedTags(t *testing.T) {
	t.Parallel()
	assert.ElementsMatch(t,
		[]string{"go", "golang", "bash", "sh", "shell", "json", "toml", "text", "txt", "plaintext"},
		slices.Collect(maps.Keys(highlightLexers())))
}

// golang is chroma's alias for go, so it takes gnoweb's go lexer, raw strings
// included.
func TestExtHighlight_GolangIsTheGoLexer(t *testing.T) {
	t.Parallel()
	assert.Same(t, highlightLexer([]byte("go")), highlightLexer([]byte("golang")))
}

// A raw string is one string token, never handed to a Go template lexer.
func TestExtHighlight_GoRawStringIsOneToken(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	require.NoError(t, newTestHighlightMarkdown().Convert([]byte("```go\nx := `{{.Name}}`\n```\n"), &out))
	assert.Contains(t, out.String(), "<span class=\"chroma-s\">`{{.Name}}`</span>")
}

// Not parallel: it holds every slot.
func TestExtHighlight_NoFreeSlotRendersPlain(t *testing.T) {
	slots := cap(highlightSlots)
	for range slots {
		highlightSlots <- struct{}{}
	}
	var out bytes.Buffer
	err := newTestHighlightMarkdown().Convert([]byte(goFence), &out)
	for range slots {
		<-highlightSlots
	}
	require.NoError(t, err)
	assert.Equal(t, "<pre><code class=\"language-go\">x := 1\n</code></pre>\n", out.String())
}

func TestExtHighlight_BlockOverTheCapRendersPlain(t *testing.T) {
	t.Parallel()
	atCap := strings.Repeat("a\n", maxHighlightedBlockBytes/2)
	overCap := strings.Repeat("a\n", maxHighlightedBlockBytes/2-1) + "ab\n"
	require.Len(t, overCap, maxHighlightedBlockBytes+1)
	for body, highlighted := range map[string]bool{atCap: true, overCap: false} {
		var out bytes.Buffer
		require.NoError(t, newTestHighlightMarkdown().Convert([]byte("```text\n"+body+"```\n"), &out))
		assert.Equal(t, highlighted, strings.HasPrefix(out.String(), `<pre class="chroma-chroma`), "%d bytes", len(body))
	}
}

// stallingLexer stalls while lexing its second token.
type stallingLexer struct{ chroma.Lexer }

func (l stallingLexer) Tokenise(options *chroma.TokeniseOptions, code string) (chroma.Iterator, error) {
	next, err := l.Lexer.Tokenise(options, code)
	pulled := 0
	return func() chroma.Token {
		if pulled++; pulled == 2 {
			time.Sleep(50 * time.Millisecond)
		}
		return next()
	}, err
}

// The rest of a block cut at the deadline follows its lexed tokens byte for
// byte, through \r\n line endings and invalid UTF-8.
func TestDeadlineLexer_RestFollowsTheLexedTokens(t *testing.T) {
	t.Parallel()
	for code, want := range map[string][2]string{
		"a\r\nb\r\nc\r\n":  {"a\n", "b\nc\n"},
		"\xff\xff\nb\nc\n": {strings.Repeat(string(utf8.RuneError), 2) + "\n", "b\nc\n"},
	} {
		lexer := deadlineLexer{stallingLexer{lexers.Get("text")}, time.Now().Add(10 * time.Millisecond)}
		iterator, err := lexer.Tokenise(nil, code)
		require.NoError(t, err)
		var lexed strings.Builder
		tokens := iterator.Tokens()
		for _, token := range tokens[:len(tokens)-1] {
			lexed.WriteString(token.Value)
		}
		assert.Equal(t, want[0], lexed.String(), "the tokens lexed by the deadline")
		assert.Equal(t, chroma.Token{Type: chroma.Text, Value: want[1]}, tokens[len(tokens)-1], "the rest")
	}
}

// slowWriter stalls its first write past the page budget.
type slowWriter struct {
	bytes.Buffer
	stalled bool
}

func (w *slowWriter) Write(p []byte) (int, error) {
	if !w.stalled {
		w.stalled = true
		time.Sleep(2 * pageHighlightBudget)
	}
	return w.Buffer.Write(p)
}

// A block's whole time is charged, not only its lexing: chroma lexes the whole
// first block before writing it, so the deadline never cuts it, then its write
// stalls past the budget, so the second block renders plain.
func TestExtHighlight_FormattingIsCharged(t *testing.T) {
	t.Parallel()
	// Enough output to fill goldmark's write buffer while the first block
	// is formatted.
	first := "```text\n" + strings.Repeat("line\n", 200) + "```\n\n"
	var out slowWriter
	require.NoError(t, newTestHighlightMarkdown().Convert([]byte(first+goFence), &out))
	assert.Equal(t, 1, strings.Count(out.String(), `<pre class="chroma-chroma`))
	assert.Contains(t, out.String(), "<pre><code class=\"language-go\">x := 1\n</code></pre>\n")
}

// Not parallel: it counts the slots held. A writer failing mid-block, as
// cappedBuffer panics past its cap, still releases the block's slot.
func TestExtHighlight_WriterPanicReleasesSlot(t *testing.T) {
	src := []byte("```go\n" + strings.Repeat("x := 1\n", 2000) + "```\n")
	for range cap(highlightSlots) + 1 {
		assert.Panics(t, func() { _ = newTestHighlightMarkdown().Convert(src, panicWriter{}) })
	}
	assert.Zero(t, len(highlightSlots))
}

type panicWriter struct{}

func (panicWriter) Write([]byte) (int, error) { panic("past the cap") }
