package gnoweb

import (
	"bufio"
	bytes "bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"runtime"
	"strings"
	"testing"
	"time"

	md "github.com/gnolang/gno/gno.land/pkg/gnoweb/markdown"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/weburl"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errWriter always returns an error on Write.
type errWriter struct{ err error }

func (w *errWriter) Write([]byte) (int, error) { return 0, w.err }

// limitWriter allows writing up to limit bytes, then returns an error.
type limitWriter struct {
	limit   int
	written int
}

func (w *limitWriter) Write(p []byte) (int, error) {
	if w.written+len(p) > w.limit {
		return 0, errors.New("write limit exceeded")
	}
	w.written += len(p)
	return len(p), nil
}

func newTestRenderer() *HTMLRenderer {
	return NewHTMLRenderer(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), NewDefaultRenderConfig(), nil)
}

func TestHTMLRenderer_RenderDocumentation_FencedBlock(t *testing.T) {
	t.Parallel()
	r := newTestRenderer()
	var buf bytes.Buffer
	err := r.RenderDocumentation(&buf, []byte("Intro.\n\n```go\nfmt.Println(\"hi\")\n```\n"))
	require.NoError(t, err)
	out := buf.String()
	require.Contains(t, out, "Intro")
	require.Contains(t, out, `<details class="b-doc-example">`)
}

// A doc comment is its package author's: no link in it passes on authority,
// autolinks included.
func TestHTMLRenderer_RenderDocumentation_LinksAreUGC(t *testing.T) {
	t.Parallel()
	r := newTestRenderer()
	var buf bytes.Buffer
	require.NoError(t, r.RenderDocumentation(&buf, []byte("See [x](https://example.org/), <https://example.net/> and [in](/r/x).\n")))
	out := buf.String()
	require.Equal(t, 3, strings.Count(out, `rel="noopener nofollow ugc"`), out)
}

func TestHTMLRenderer_RenderDocumentation_StripsRawHTML(t *testing.T) {
	t.Parallel()
	// Raw HTML in doc strings is stripped by Goldmark's default safe mode
	// and replaced with an omitted-comment placeholder.
	r := newTestRenderer()
	var buf bytes.Buffer
	err := r.RenderDocumentation(&buf, []byte("<script>alert('xss')</script>"))
	require.NoError(t, err)
	out := buf.String()
	require.NotContains(t, out, "<script>")
	require.NotContains(t, out, "alert('xss')")
}

func TestHTMLRenderer_RenderDocumentation_EmptyInput(t *testing.T) {
	t.Parallel()
	r := newTestRenderer()
	var buf bytes.Buffer
	require.NoError(t, r.RenderDocumentation(&buf, nil))
	require.Empty(t, buf.String())
}

func TestHTMLRenderer_RenderDocumentation_EmphasisGuardActive(t *testing.T) {
	r := newTestRenderer()
	var buf bytes.Buffer
	src := []byte(strings.Repeat("*x* ", md.MaxEmphasisDelimitersPerBlock*3))
	require.NoError(t, r.RenderDocumentation(&buf, src))
	// Over-cap emphasis renders as literal text, so the <em> count is bounded by
	// the per-block cap rather than the span count — proving documentationGM
	// carries the guard.
	n := strings.Count(buf.String(), "<em>")
	assert.LessOrEqualf(t, n, md.MaxEmphasisDelimitersPerBlock, "documentationGM lacks the emphasis guard: <em>=%d", n)
}

// The `{#id}` suffix gnovm/pkg/doc writes after a heading becomes its id.
func TestHTMLRenderer_RenderDocumentation_HeadingID(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, newTestRenderer().RenderDocumentation(&buf, []byte("### Title {#hdr-Title}\n")))
	assert.Equal(t, "<h3 id=\"hdr-Title\">Title</h3>\n", buf.String())
}

// TestHTMLRenderer_RenderDocumentation_HeadingAttributesLinear renders one
// heading of n nested attribute blocks, then of 4n. goldmark's attribute step
// takes 16 times as long on the larger one, so a bound of 10 passes linear
// time and fails goldmark's.
func TestHTMLRenderer_RenderDocumentation_HeadingAttributesLinear(t *testing.T) {
	r := newTestRenderer()
	measure := func(n int) time.Duration {
		src := []byte("### h " + strings.Repeat("{a=", n) + " {#hdr-h}\n")
		best := time.Duration(1<<63 - 1)
		for range 5 {
			runtime.GC()
			start := time.Now()
			require.NoError(t, r.RenderDocumentation(io.Discard, src))
			best = min(best, time.Since(start))
		}
		return best
	}
	const n = 2000
	small, large := measure(n), measure(4*n)
	if large < 20*time.Millisecond {
		return // below this the ratio is noise; nothing quadratic stays there
	}
	assert.Less(t, large, 10*small, "n=%d took %v, 4n took %v", n, small, large)
}

func TestRenderer_RenderRealm_Markdown(t *testing.T) {
	r := newTestRenderer()
	w := &bytes.Buffer{}
	u := &weburl.GnoURL{Path: "/r/test"}
	src := []byte(`# Hello\n\nThis is a **test**.`)
	toc, err := r.RenderRealm(w, u, src, RealmRenderContext{
		ChainId: "dev",
		Remote:  "127.0.0.1:26657",
	})
	require.NoError(t, err)
	assert.Regexp(t, "<h1[^>]*>.*Hello.*</h1>", w.String())
	assert.Contains(t, w.String(), "<strong>test</strong>")
	assert.NotNil(t, toc)
}

// Display math ends at any line that would interrupt a paragraph, footnote
// definitions included: the default config hands the footnote extension's
// block parser to the math extension.
func TestRenderRealm_MathEndsAtFootnoteDefinition(t *testing.T) {
	r := newTestRenderer()
	w := &bytes.Buffer{}
	src := []byte("$$\nx\n[^1]: note\n$$\n\nsee[^1]")
	_, err := r.RenderRealm(w, &weburl.GnoURL{Path: "/r/test"}, src, RealmRenderContext{ChainId: "dev"})
	require.NoError(t, err)
	assert.NotContains(t, w.String(), "<math")
	assert.Contains(t, w.String(), "<p>$$\nx</p>")
	assert.Contains(t, w.String(), `<li id="fn:1">`)
}

// A ```math fence is display math; the syntax highlighter still renders
// every other fence, and a math fence the converter rejects.
func TestRenderRealm_MathFence(t *testing.T) {
	r := newTestRenderer()
	w := &bytes.Buffer{}
	src := []byte("```math\nx^2\n```\n\n```go\nx := 1\n```\n\n```math\n\\begin{matrix}\n```\n")
	_, err := r.RenderRealm(w, &weburl.GnoURL{Path: "/r/test"}, src, RealmRenderContext{ChainId: "dev"})
	require.NoError(t, err)
	out := w.String()
	assert.Equal(t, 1, strings.Count(out, "<math"), out)
	assert.Contains(t, out, `<span class="chroma-nx">x</span>`)
	assert.Contains(t, out, "<pre><code class=\"language-math\">\\begin{matrix}\n</code></pre>")
}

func TestRenderRealm_ForeignBudgetResetsPerCall(t *testing.T) {
	r := newTestRenderer()
	var src strings.Builder
	for range md.MaxGnoForeignBlocksPerConvert {
		src.WriteString("\n\n<gno-foreign>\nok\n</gno-foreign>\n")
	}
	u := &weburl.GnoURL{Path: "/r/test"}
	for i := range 2 {
		var out bytes.Buffer
		_, err := r.RenderRealm(&out, u, []byte(src.String()), RealmRenderContext{})
		require.NoError(t, err)
		assert.Equal(t, md.MaxGnoForeignBlocksPerConvert, strings.Count(out.String(), `class="gno-foreign"`), "render %d", i+1)
	}
}

// A line opening more containers than MaxContainerDepth renders that many and
// no more.
func TestRenderRealm_ContainerDepthCapped(t *testing.T) {
	const extra = 8
	deep := md.MaxContainerDepth + extra
	var refs, defs strings.Builder
	for i := range deep {
		fmt.Fprintf(&refs, "[^%d]", i)
		fmt.Fprintf(&defs, "[^%d]: ", i)
	}
	cases := []struct {
		name, src string
		tags      []string
		contains  []string
	}{
		{"blockquote", strings.Repeat(">", deep) + " a", []string{"<blockquote>"}, []string{strings.Repeat("&gt;", extra) + " a"}},
		{"bullet list", strings.Repeat("- ", deep) + "a", []string{"<ul>"}, []string{strings.Repeat("- ", extra) + "a"}},
		{"blockquote and list", strings.Repeat("> - ", deep/2) + "a", []string{"<blockquote>", "<ul>"}, []string{strings.Repeat("&gt; - ", extra/2) + "a"}},
		{"footnote definition", refs.String() + "\n\n" + defs.String() + "a", []string{`<li id="fn:`}, nil},
		{
			"blockquote inside a foreign block",
			"<gno-foreign>\n" + strings.Repeat(">", deep) + " a\n</gno-foreign>\n",
			[]string{"<blockquote>"},
			[]string{`class="gno-foreign"`, strings.Repeat("&gt;", extra) + " a"},
		},
		{
			"footnote definition inside a foreign block",
			"<gno-foreign>\n" + refs.String() + "\n\n" + defs.String() + "a\n</gno-foreign>\n",
			[]string{`<li id="fn:`},
			[]string{`class="gno-foreign"`},
		},
	}
	r := newTestRenderer()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			_, err := r.RenderRealm(&out, &weburl.GnoURL{Path: "/r/test"}, []byte(tc.src), RealmRenderContext{})
			require.NoError(t, err)
			opened := 0
			for _, tag := range tc.tags {
				opened += strings.Count(out.String(), tag)
			}
			assert.Equal(t, md.MaxContainerDepth, opened)
			for _, want := range tc.contains {
				assert.Contains(t, out.String(), want)
			}
		})
	}

	t.Run("documentation", func(t *testing.T) {
		var out bytes.Buffer
		require.NoError(t, r.RenderDocumentation(&out, []byte(strings.Repeat(">", deep)+" a")))
		assert.Equal(t, md.MaxContainerDepth, strings.Count(out.String(), "<blockquote>"))
	})

	// The capped parser keeps goldmark's paragraph transformers, which resolve
	// link reference definitions.
	t.Run("link reference definition", func(t *testing.T) {
		var out bytes.Buffer
		_, err := r.RenderRealm(&out, &weburl.GnoURL{Path: "/r/test"}, []byte("[a]\n\n[a]: /x\n"), RealmRenderContext{})
		require.NoError(t, err)
		assert.Contains(t, out.String(), `href="/x"`)
	})

	// A list refused at the cap leaves the next list on the page intact.
	t.Run("list after a refused list", func(t *testing.T) {
		var out bytes.Buffer
		src := strings.Repeat("- ", md.MaxContainerDepth) + "a\n" + strings.Repeat(" ", 2*md.MaxContainerDepth-2) + "- b\n\nc\n- d\n"
		_, err := r.RenderRealm(&out, &weburl.GnoURL{Path: "/r/test"}, []byte(src), RealmRenderContext{})
		require.NoError(t, err)
		assert.Contains(t, out.String(), "<li>d</li>")
	})
}

// TestNewHTMLRenderer_ConfigBuildsMoreThanOneRenderer renders through one
// renderer before building the next from the same config.
func TestNewHTMLRenderer_ConfigBuildsMoreThanOneRenderer(t *testing.T) {
	cfg := NewDefaultRenderConfig()
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	src := []byte("## Title\n\n" + strings.Repeat(">", md.MaxContainerDepth+8) + " a")
	for i := range 2 {
		r := NewHTMLRenderer(logger, cfg, nil)

		var out bytes.Buffer
		_, err := r.RenderRealm(&out, &weburl.GnoURL{Path: "/r/test"}, src, RealmRenderContext{})
		require.NoError(t, err, "renderer %d", i)
		assert.Equal(t, md.MaxContainerDepth, strings.Count(out.String(), "<blockquote>"), "renderer %d", i)
		assert.Contains(t, out.String(), `id="title"`, "renderer %d", i)
	}
}

func TestRenderRealm_OverSizeCapServesEscapedPlainText(t *testing.T) {
	r := newTestRenderer()
	// > 1 MiB. If goldmark ran, output would contain <h1>; if the raw bytes were
	// reflected unescaped, it would contain <script>. The fallback must do neither.
	src := []byte(strings.Repeat("# Heading <script>\n\n", (maxMarkdownRenderBytes/20)+100))
	require.Greater(t, len(src), maxMarkdownRenderBytes)

	var buf bytes.Buffer
	u := &weburl.GnoURL{Path: "/r/mock/path"}
	toc, err := r.RenderRealm(&buf, u, src, RealmRenderContext{})
	require.NoError(t, err)
	assert.Empty(t, toc.Toc.Items)
	out := buf.String()
	assert.NotContains(t, out, "<h1", "goldmark must not run on oversize input")
	assert.NotContains(t, out, "<script>", "raw content must be escaped")
	assert.Contains(t, out, "&lt;script&gt;", "content is shown as escaped plain text")
	assert.Contains(t, out, "gno-alert-warning", "the notice reuses the markdown warning-alert styling")
	assert.Contains(t, out, "too large to render", "a notice explains why the page is unstyled")
}

func TestRenderRealm_UnderSizeCapRendersNormally(t *testing.T) {
	r := newTestRenderer()
	var buf bytes.Buffer
	u := &weburl.GnoURL{Path: "/r/mock/path"}
	_, err := r.RenderRealm(&buf, u, []byte("# Title\n\nbody\n"), RealmRenderContext{})
	require.NoError(t, err)
	assert.Contains(t, buf.String(), "<h1")
	assert.NotContains(t, buf.String(), "gno-render-plaintext")
}

// goldmark v1.8.2 panics on a short line ending in a tab and a fence character
// inside a container (yuin/goldmark#568); gnoweb renders it as text.
func TestRender_TabBeforeFenceCharDoesNotPanic(t *testing.T) {
	r := newTestRenderer()
	cases := []struct{ name, src, want string }{
		{"footnote, backtick", "a[^1]\n\n[^1]:\t`\n", "<p>`"},
		{"blockquote in a list", "1. > \t`\n", "<p>`</p>"},
		{"footnote inside a foreign block", "<gno-foreign>\na[^1]\n\n[^1]:\t`\n</gno-foreign>\n", "<p>`"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			_, err := r.RenderRealm(&out, &weburl.GnoURL{Path: "/r/test"}, []byte(tc.src), RealmRenderContext{})
			require.NoError(t, err)
			assert.Contains(t, out.String(), tc.want)
		})
	}

	var out bytes.Buffer
	require.NoError(t, r.RenderDocumentation(&out, []byte("1. > \t`\n")))
	assert.Contains(t, out.String(), "<p>`</p>", "documentation")
}

// 4,000 empty forms are 132 KB of markdown and about 12 MB of HTML, since each
// form renders its own command block.
func TestRenderRealm_OverOutputCapServesPlainText(t *testing.T) {
	var logs bytes.Buffer
	r := NewHTMLRenderer(slog.New(slog.NewTextHandler(&logs, nil)), NewDefaultRenderConfig(), nil)
	src := []byte("## Forms\n\n" + strings.Repeat("<gno-form exec=\"F\">\n</gno-form>\n\n", 4000))
	require.Less(t, len(src), maxMarkdownRenderBytes)

	var buf bytes.Buffer
	_, err := r.RenderRealm(&buf, &weburl.GnoURL{Path: "/r/mock/path"}, src, RealmRenderContext{})
	require.NoError(t, err)
	out := buf.String()
	assert.Less(t, len(out), 2*len(src))
	assert.NotContains(t, out, "<form")
	assert.Contains(t, out, "gno-render-plaintext")
	assert.Contains(t, logs.String(), "path=/r/mock/path len=132010")
}

// 100 headings of 10 KB of quotes render 6 MB of article and 5 MB of table of
// contents, so only the two together pass the cap.
func TestRenderRealm_TocSharesOutputCap(t *testing.T) {
	r := newTestRenderer()
	var buf bytes.Buffer
	meta, err := r.RenderRealm(&buf, &weburl.GnoURL{Path: "/r/mock/path"}, []byte("## A\n"), RealmRenderContext{})
	require.NoError(t, err)
	assert.Len(t, meta.Toc.Items, 1)
	assert.NotContains(t, buf.String(), "b-toc", "the table of contents is charged, never written into the article")

	buf.Reset()
	src := []byte("# Title\n\nA paragraph long enough to be the page's description.\n\n" + strings.Repeat("## "+strings.Repeat(`"`, 10_000)+"\n\n", 100))
	meta, err = r.RenderRealm(&buf, &weburl.GnoURL{Path: "/r/mock/path"}, src, RealmRenderContext{})
	require.NoError(t, err)
	assert.Contains(t, buf.String(), "gno-render-plaintext")
	assert.Empty(t, meta.Toc.Items, "the table of contents links headings the page no longer shows")
	assert.Empty(t, meta.Title, "the page's title comes from a document it shows as plain text")
	assert.Empty(t, meta.Description, "the page's description comes from a document it shows as plain text")
}

// One code block of 60,000 empty lines is 60 KB of doc comment and more HTML
// than the cap, since chroma writes a numbered span per line. A block the
// highlight budget cuts short still formats its rest that way.
func TestRenderDocumentation_OverOutputCapServesPlainText(t *testing.T) {
	r := newTestRenderer()
	src := []byte("```\n" + strings.Repeat("\n", 60_000) + "```\n")
	require.Less(t, len(src), maxMarkdownRenderBytes)

	var buf bytes.Buffer
	require.NoError(t, r.RenderDocumentation(&buf, src))
	out := buf.String()
	assert.Less(t, len(out), 2*len(src))
	assert.NotContains(t, out, `<details class="b-doc-example">`)
	assert.Contains(t, out, "gno-render-plaintext")
}

// 50,000 blank lines are 50 KB of source and about 9.6 MB of HTML, since each
// line renders its own numbered span.
func TestRenderSource_OverOutputCapServesPlainText(t *testing.T) {
	r := newTestRenderer()
	var buf bytes.Buffer
	require.NoError(t, r.RenderSource(&buf, "/r/mock/path/a.gno", bytes.Repeat([]byte("\n"), 50_000)))
	assert.Less(t, buf.Len(), 100_000)
	assert.Contains(t, buf.String(), "gno-render-plaintext")
	assert.Contains(t, buf.String(), "too large to render")
}

func TestRenderCapped(t *testing.T) {
	write := func(n int) func(*cappedBuffer) error {
		return func(w *cappedBuffer) error {
			_, err := w.Write(make([]byte, n))
			return err
		}
	}

	var out bytes.Buffer
	fellBack, err := renderCapped(&out, 16, write(16))
	require.NoError(t, err)
	assert.False(t, fellBack)
	assert.Equal(t, 16, out.Len())

	out.Reset()
	fellBack, err = renderCapped(&out, 16, write(17))
	require.NoError(t, err)
	assert.True(t, fellBack)
	assert.Zero(t, out.Len(), "nothing of a render past the cap reaches w")

	// bufio hands a string longer than its buffer to the writer's WriteString,
	// past Write, whenever the writer has one.
	fellBack, err = renderCapped(&out, 8000, func(w *cappedBuffer) error {
		bw := bufio.NewWriter(w)
		for range 3 {
			_, _ = bw.WriteString(strings.Repeat("x", 5000))
		}
		return bw.Flush()
	})
	require.NoError(t, err)
	assert.True(t, fellBack)

	assert.PanicsWithValue(t, "boom", func() {
		_, _ = renderCapped(&out, 16, func(*cappedBuffer) error { panic("boom") })
	})
	assert.Panics(t, func() {
		_, _ = renderCapped(&out, 16, func(*cappedBuffer) error {
			var m map[string]int
			m["k"] = 1 // a runtime.Error: an error, and still not the cap
			return nil
		})
	})
}

// A budget of three and a half docs renders one; a triple doc passes what is
// left and spends it, so the next small one shows as plain text too, under no
// second notice.
func TestPageDocRenderer_SharesOneBudget(t *testing.T) {
	var logs bytes.Buffer
	r := NewHTMLRenderer(slog.New(slog.NewTextHandler(&logs, nil)), NewDefaultRenderConfig(), nil)
	small := []byte("```\nx\n```\n\n```\ny\n```\n")
	var one bytes.Buffer
	require.NoError(t, r.RenderDocumentation(&one, small))

	budget := 3*one.Len() + one.Len()/2
	docs := &pageDocRenderer{HTMLRenderer: r, path: "/r/mock/path", left: budget}
	var buf bytes.Buffer
	require.NoError(t, docs.RenderDocumentation(&buf, small))
	assert.Equal(t, budget-one.Len(), docs.left)

	buf.Reset()
	require.NoError(t, docs.RenderDocumentation(&buf, bytes.Repeat(small, 3)))
	assert.Contains(t, buf.String(), "gno-render-plaintext")
	assert.Contains(t, buf.String(), "too large to render")

	buf.Reset()
	require.NoError(t, docs.RenderDocumentation(&buf, small))
	assert.Contains(t, buf.String(), "gno-render-plaintext")
	assert.NotContains(t, buf.String(), "too large to render")
	assert.Equal(t, 1, strings.Count(logs.String(), "path=/r/mock/path"))
}

// A part fits only with what it adds beside it, and is charged both, less what
// it embeds that the page already paid for.
func TestRenderPart_ChargesBeside(t *testing.T) {
	part := func(w io.Writer) error { _, err := w.Write(make([]byte, 100)); return err }

	docs := newDocPage(newTestRenderer(), "", maxRenderOutputBytes-150)
	fits, err := renderPart(docs, io.Discard, 0, 60, part)
	require.NoError(t, err)
	assert.False(t, fits)
	assert.Equal(t, 150, docs.left)

	fits, err = renderPart(docs, io.Discard, 10, 60, part)
	require.NoError(t, err)
	assert.True(t, fits)
	assert.Equal(t, 0, docs.left)
}

// A page whose budget a README used up logs its first doc comment's fallback,
// and only that one.
func TestPageDocRenderer_LogsBudgetUsedBeforeFirstDoc(t *testing.T) {
	var logs bytes.Buffer
	r := NewHTMLRenderer(slog.New(slog.NewTextHandler(&logs, nil)), NewDefaultRenderConfig(), nil)
	docs := newDocPage(r, "/r/demo/foo", maxRenderOutputBytes)
	var buf bytes.Buffer
	require.NoError(t, docs.RenderDocumentation(&buf, []byte("hello *world*")))
	require.NoError(t, docs.RenderDocumentation(&buf, []byte("hello *world*")))
	assert.Equal(t, 2, strings.Count(buf.String(), "gno-render-plaintext"))
	assert.Equal(t, 1, strings.Count(logs.String(), "path=/r/demo/foo "))
}

// A signature is charged to the page like a doc comment.
func TestPageDocRenderer_ChargesSignatures(t *testing.T) {
	docs := newDocPage(newTestRenderer(), "", 0)
	var buf bytes.Buffer
	require.NoError(t, docs.RenderSource(&buf, "sig.gno", []byte("func F()")))
	assert.Equal(t, maxRenderOutputBytes-buf.Len(), docs.left)
}

// A doc comment past the input cap is charged its plain text, not the rest of
// the page's budget.
func TestPageDocRenderer_OverSizeInputKeepsBudget(t *testing.T) {
	docs := newDocPage(newTestRenderer(), "", 0)
	var buf bytes.Buffer
	require.NoError(t, docs.RenderDocumentation(&buf, bytes.Repeat([]byte("a"), maxMarkdownRenderBytes+1)))
	assert.Equal(t, maxRenderOutputBytes-buf.Len(), docs.left)
	buf.Reset()
	require.NoError(t, docs.RenderDocumentation(&buf, []byte("hello *world*")))
	assert.Contains(t, buf.String(), "<em>world</em>")
}

func TestRenderDocumentation_OverSizeCapServesEscapedPlainText(t *testing.T) {
	r := newTestRenderer()
	src := []byte(strings.Repeat("# Heading <script>\n\n", (maxMarkdownRenderBytes/20)+100))
	require.Greater(t, len(src), maxMarkdownRenderBytes)

	var buf bytes.Buffer
	require.NoError(t, r.RenderDocumentation(&buf, src))
	out := buf.String()
	assert.NotContains(t, out, "<h1", "goldmark must not run on oversize input")
	assert.NotContains(t, out, "<script>", "raw content must be escaped")
	assert.Contains(t, out, "&lt;script&gt;", "content is shown as escaped plain text")
	assert.Contains(t, out, "gno-alert-warning", "the notice reuses the markdown warning-alert styling")
	assert.Contains(t, out, "too large to render", "a notice explains why the page is unstyled")
}

func TestRenderSource_OverSizeCapServesEscapedPlainText(t *testing.T) {
	r := newTestRenderer()
	src := []byte(strings.Repeat("# Heading <script>\n\n", (maxMarkdownRenderBytes/20)+100))
	require.Greater(t, len(src), maxMarkdownRenderBytes)

	var buf bytes.Buffer
	require.NoError(t, r.RenderSource(&buf, "big.gno", src))
	out := buf.String()
	assert.NotContains(t, out, "<script>", "raw content must be escaped")
	assert.Contains(t, out, "&lt;script&gt;", "content is shown as escaped plain text")
	assert.Contains(t, out, "gno-alert-warning", "the notice reuses the markdown warning-alert styling")
	assert.Contains(t, out, "too large to render", "chroma must not run on oversize input")
}

func TestRenderSource_SlowLexerServesEscapedPlainText(t *testing.T) {
	r := newTestRenderer()
	// Under the size cap, but a deployable .gno file: the go lexer hands this
	// raw string's body to a template sub-lexer quadratic on `{{/*`, tens of
	// seconds at 64 KiB.
	src := []byte("package p\n\nvar x = `<script>" + strings.Repeat("{{/*a}}", (64<<10)/7) + "`\n")
	require.Less(t, len(src), maxMarkdownRenderBytes)

	out := renderTimed(t, 10*maxSourceHighlightDuration, func(w io.Writer) error { return r.RenderSource(w, "slow.gno", src) })
	assert.NotContains(t, out, "<script>", "raw content must be escaped")
	assert.Contains(t, out, "&lt;script&gt;", "content is shown as escaped plain text")
	assert.Contains(t, out, "too slow to highlight", "a slow lexer falls back to plain text")
}

// TestRenderer_LinkRefDefsLinear renders a paragraph of link reference
// definitions through each goldmark instance gnoweb runs and fails when four
// times the definitions take more than ten times as long, as in assertLinear
// of the markdown package.
func TestRenderer_LinkRefDefsLinear(t *testing.T) {
	r := newTestRenderer()
	realm := func(src []byte) error {
		_, err := r.RenderRealm(io.Discard, &weburl.GnoURL{Path: "/r/x/y"}, src, RealmRenderContext{})
		return err
	}
	for name, tc := range map[string]struct {
		render func([]byte) error
		gen    func(n int) string
	}{
		"realm":         {realm, func(n int) string { return strings.Repeat("[a]: /x\n", n) }},
		"realm-quote":   {realm, func(n int) string { return strings.Repeat("> [a]: /x\n", n) }},
		"realm-foreign": {realm, func(n int) string { return "<gno-foreign>\n" + strings.Repeat("[a]: /x\n", n) + "</gno-foreign>\n" }},
		"documentation": {
			func(src []byte) error { return r.RenderDocumentation(io.Discard, src) },
			func(n int) string { return strings.Repeat("[a]: /x\n", n) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			measure := func(src []byte) time.Duration {
				runtime.GC()
				start := time.Now()
				require.NoError(t, tc.render(src))
				return time.Since(start)
			}
			// The sizes alternate so a burst of runner load slows both.
			smallSrc, largeSrc := []byte(tc.gen(20000)), []byte(tc.gen(80000))
			small, large := time.Duration(math.MaxInt64), time.Duration(math.MaxInt64)
			for range 5 {
				small = min(small, measure(smallSrc))
				large = min(large, measure(largeSrc))
			}
			if large < 20*time.Millisecond {
				return // below this the ratio is noise
			}
			assert.Less(t, large, 10*small, "20000 definitions took %v, 80000 took %v", small, large)
		})
	}
}

// paddedTable returns a table with k header columns and k one-cell rows,
// which goldmark pads to k*(k+1) cells from about 8 bytes of source per
// column.
func paddedTable(k int) string {
	return "|" + strings.Repeat("h|", k) + "\n|" + strings.Repeat("-|", k) + "\n" + strings.Repeat("|x|\n", k)
}

// reflinkFlood returns n references `[x][r]` to one definition whose
// destination is dest: unbounded, it renders n copies of dest.
func reflinkFlood(n int, dest string) string {
	return "[r]: " + dest + "\n\n" + strings.Repeat("[x][r]\n", n)
}

// floodDest is a 10 KB destination, so 2,000 references to it would render
// 20 MB of links from a 24 KB source.
var floodDest = "https://example.com/" + strings.Repeat("a", 10_000)

// floodLinks is how many references to floodDest fit in one Convert.
var floodLinks = md.MaxReferenceBytesPerConvert / len(floodDest)

// renderRealm renders src as a realm page and returns the HTML.
func renderRealm(t *testing.T, src string) string {
	t.Helper()
	var buf bytes.Buffer
	_, err := newTestRenderer().RenderRealm(&buf, &weburl.GnoURL{Path: "/r/mock/path"}, []byte(src), RealmRenderContext{})
	require.NoError(t, err)
	return buf.String()
}

func TestRenderRealm_PaddedTableOverBudgetStaysText(t *testing.T) {
	src := paddedTable(2_000) // 4,002,000 cells
	out := renderRealm(t, src)
	assert.NotContains(t, out, "<table")
	assert.Less(t, len(out), 2*len(src))
}

// A table is charged the cells goldmark builds, outer pipes adding no column:
// 2 columns by 8,192 rows spend the whole budget, so the one-cell table after
// it stays text.
func TestRenderRealm_TableChargedItsBuiltCells(t *testing.T) {
	src := "|a|b|\n|-|-|\n" + strings.Repeat("|x|y|\n", 8_191) + "\nc|\n-|\n" // 16,384 cells, then 1
	out := renderRealm(t, src)
	assert.Equal(t, 1, strings.Count(out, "<table"))
	assert.Equal(t, 16_382, strings.Count(out, "<td"))
}

// Only the first delimiter row sets the columns; a wider dash-only row below
// it is a body row cut to 2 cells.
func TestRenderRealm_LaterDelimiterRowsAddNoColumn(t *testing.T) {
	wide := strings.Repeat("-|", 900) + "\n"
	out := renderRealm(t, "a|b\n-|-\n"+strings.Repeat(wide, 20)) // 42 cells
	assert.Equal(t, 1, strings.Count(out, "<table"))
	assert.Equal(t, 40, strings.Count(out, "<td"))
}

// A delimiter row with alignment colons, spaces and CRLF endings is charged
// its own columns.
func TestRenderRealm_AlignedCRLFTableRenders(t *testing.T) {
	src := "| h | h |\r\n| :- | -: |\r\n" + strings.Repeat("| x | y |\r\n", 8_000) // 16,002 cells
	out := renderRealm(t, src)
	assert.Equal(t, 1, strings.Count(out, "<table"))
	assert.Equal(t, 16_000, strings.Count(out, "<td"))
}

func TestRenderRealm_TableUnderBudgetRenders(t *testing.T) {
	out := renderRealm(t, paddedTable(100)) // 10,100 cells
	assert.Equal(t, 1, strings.Count(out, "<table"))
}

func TestRenderRealm_ForeignBlocksShareTableBudget(t *testing.T) {
	block := "<gno-foreign>\n" + paddedTable(80) + "</gno-foreign>\n\n" // 6,480 cells each
	out := renderRealm(t, strings.Repeat(block, 3))
	assert.Equal(t, 2, strings.Count(out, "<table"))
}

func TestRenderRealm_TableAfterLeadingLinesIsCharged(t *testing.T) {
	block := "lead\n" + paddedTable(80) + "\n" // 6,480 cells each
	out := renderRealm(t, strings.Repeat(block, 3))
	assert.Equal(t, 2, strings.Count(out, "<table"))
}

func TestRenderRealm_PipesOutsideATableCostNothing(t *testing.T) {
	prose := "x\n" + strings.Repeat("|", 50) + "\n" + strings.Repeat("x\n", 148) // pipes alone are no delimiter row
	out := renderRealm(t, prose+"\n"+paddedTable(100))
	assert.Equal(t, 1, strings.Count(out, "<table"))
}

// A cell's escaped pipes, what sanitize.TableCell writes for every `|`, add no
// column, so they do not push a small table past the cell budget.
func TestRenderRealm_EscapedPipesDoNotWidenTable(t *testing.T) {
	name := strings.Repeat(`\|`, 100)
	src := "|name|a|b|\n|-|-|-|\n" + strings.Repeat("|alice|1|2|\n", 199) + "|" + name + "|1|2|\n"
	out := renderRealm(t, src)
	assert.Equal(t, 1, strings.Count(out, "<table"))
	assert.Equal(t, 600, strings.Count(out, "<td"))
}

func TestRenderRealm_ReferenceFloodIsBounded(t *testing.T) {
	out := renderRealm(t, reflinkFlood(2_000, floodDest))
	assert.Equal(t, floodLinks, strings.Count(out, floodDest))
	assert.Contains(t, out, "[x][r]", "a reference past the budget stays text")
}

func TestRenderRealm_ForeignBlocksShareReferenceBudget(t *testing.T) {
	block := "<gno-foreign>\n" + reflinkFlood(200, floodDest) + "</gno-foreign>\n\n"
	assert.Equal(t, floodLinks, strings.Count(renderRealm(t, strings.Repeat(block, 3)), floodDest))
}

func TestRenderRealm_ForeignBlockFindsPageBudgetSpent(t *testing.T) {
	src := reflinkFlood(2_000, floodDest) + "\n<gno-foreign>\n" + reflinkFlood(200, floodDest) + "</gno-foreign>\n"
	assert.Equal(t, floodLinks, strings.Count(renderRealm(t, src), floodDest))
}

// A reference costing exactly what is left still renders.
func TestRenderRealm_ReferenceBudgetSpentExactly(t *testing.T) {
	dest := "/" + strings.Repeat("a", 1_023)
	require.Zero(t, md.MaxReferenceBytesPerConvert%len(dest))
	out := renderRealm(t, reflinkFlood(md.MaxReferenceBytesPerConvert/len(dest)+1, dest))
	assert.Equal(t, md.MaxReferenceBytesPerConvert/len(dest), strings.Count(out, `"`+dest+`"`))
}

func TestRenderRealm_ReferenceTitlesCountAgainstBudget(t *testing.T) {
	title := strings.Repeat("t", 10_000)
	src := "[r]: /a \"" + title + "\"\n\n" + strings.Repeat("![x][r]\n", 2_000)
	assert.Equal(t, md.MaxReferenceBytesPerConvert/(len("/a")+len(title)), strings.Count(renderRealm(t, src), title))
}

func TestRenderDocumentation_ReferenceFloodIsBounded(t *testing.T) {
	r := newTestRenderer()
	var buf bytes.Buffer
	require.NoError(t, r.RenderDocumentation(&buf, []byte(reflinkFlood(2_000, floodDest))))
	assert.Equal(t, floodLinks, strings.Count(buf.String(), floodDest))
}

func TestRenderer_RenderSource_Gno(t *testing.T) {
	r := newTestRenderer()
	w := &bytes.Buffer{}
	src := []byte("package main\nfunc main() {}\n")
	err := r.RenderSource(w, "foo.gno", src)
	require.NoError(t, err)
	assert.Contains(t, w.String(), "chroma-") // chroma CSS classes
}

// Past the page's deadline, a doc comment and everything after it is plain
// text charged to the page, under one notice, with one log line.
func TestPageDocRenderer_DeadlineSpendsThePage(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	r := NewHTMLRenderer(slog.New(slog.NewTextHandler(&logs, nil)), NewDefaultRenderConfig(), nil)
	p := newDocPage(r, "/r/demo/foo", 0)
	p.deadline = time.Now().Add(-time.Second)

	var buf bytes.Buffer
	require.NoError(t, p.RenderDocumentation(&buf, []byte("hello *world*")))
	require.NoError(t, p.RenderSource(&buf, "sig.gno", []byte("func F()")))
	require.NoError(t, p.RenderDocumentation(&buf, []byte("hello *world*")))

	out := buf.String()
	assert.Equal(t, 3, strings.Count(out, "gno-render-plaintext"))
	assert.Equal(t, 1, strings.Count(out, "too slow to render"))
	assert.NotContains(t, out, "chroma-")
	assert.NotContains(t, out, "<em>")
	assert.Equal(t, maxRenderOutputBytes-buf.Len(), p.left)
	assert.Equal(t, 1, strings.Count(logs.String(), "render deadline passed"))
	assert.Contains(t, logs.String(), "path=/r/demo/foo")
}

// chroma stopping on a page with a deadline means the deadline passed while it
// lexed: the page is spent under its own notice. On a page with none, only that
// source is plain text, under the source view's notice.
func TestPageDocRenderer_ChromaStop(t *testing.T) {
	t.Parallel()
	stopped := func(*cappedBuffer) error { return errSlowHighlight }

	for name, tc := range map[string]struct {
		deadline   time.Time
		wantNotice string
		wantSpent  bool
	}{
		"page deadline": {time.Now().Add(time.Hour), "too slow to render", true},
		"no deadline":   {time.Time{}, "too slow to highlight", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newDocPage(newTestRenderer(), "", 0)
			p.deadline = tc.deadline

			var buf bytes.Buffer
			require.NoError(t, p.render(&buf, []byte("func F()"), stopped))
			assert.Contains(t, buf.String(), tc.wantNotice)
			assert.Contains(t, buf.String(), "gno-render-plaintext")
			assert.Equal(t, tc.wantSpent, p.spent)
		})
	}
}

// chroma lexes a signature until the page's deadline, not for its own
// maxSourceHighlightDuration: past the deadline it stops at the first token.
func TestPageDocRenderer_ChromaStopsAtThePageDeadline(t *testing.T) {
	t.Parallel()
	p := newDocPage(newTestRenderer(), "", 0)
	p.deadline = time.Now().Add(-time.Second)

	err := p.highlight(io.Discard, "sig.gno", []byte("func F()"))
	assert.ErrorIs(t, err, errSlowHighlight)
}

// A deadline that passes between two calls spends the page from the next one.
func TestPageDocRenderer_DeadlinePassingMidPageSpendsTheRest(t *testing.T) {
	t.Parallel()
	p := newDocPage(newTestRenderer(), "", 0)
	p.deadline = time.Now().Add(time.Hour)

	var buf bytes.Buffer
	require.NoError(t, p.RenderSource(&buf, "sig.gno", []byte("func F()")))
	p.deadline = time.Now().Add(-time.Second)
	require.NoError(t, p.RenderDocumentation(&buf, []byte("hello *world*")))
	require.NoError(t, p.RenderSource(&buf, "sig.gno", []byte("func G()")))

	out := buf.String()
	assert.Contains(t, out, "chroma-", "the call before the deadline renders")
	assert.NotContains(t, out, "<em>")
	assert.Equal(t, 2, strings.Count(out, "gno-render-plaintext"))
	assert.Equal(t, 1, strings.Count(out, "too slow to render"))
}

// A doc comment too large to render does not silence the notice of a deadline
// passing after it: each cause of plain text is named once.
func TestPageDocRenderer_EachFallbackCauseGetsItsNotice(t *testing.T) {
	t.Parallel()
	p := newDocPage(newTestRenderer(), "", 0)
	p.deadline = time.Now().Add(time.Hour)

	var buf bytes.Buffer
	require.NoError(t, p.RenderDocumentation(&buf, bytes.Repeat([]byte("x"), maxMarkdownRenderBytes+1)))
	p.deadline = time.Now().Add(-time.Second)
	require.NoError(t, p.RenderDocumentation(&buf, []byte("hello *world*")))
	require.NoError(t, p.RenderSource(&buf, "sig.gno", []byte("func G()")))

	out := buf.String()
	assert.Equal(t, 3, strings.Count(out, "gno-render-plaintext"))
	assert.Equal(t, 1, strings.Count(out, "too large to render"))
	assert.Equal(t, 1, strings.Count(out, "too slow to render"))
}

// Before its deadline the page renders.
func TestPageDocRenderer_DeadlineAheadRenders(t *testing.T) {
	t.Parallel()
	p := newDocPage(newTestRenderer(), "", 0)
	p.deadline = time.Now().Add(time.Hour)

	var buf bytes.Buffer
	require.NoError(t, p.RenderDocumentation(&buf, []byte("hello *world*")))
	require.NoError(t, p.RenderSource(&buf, "foo.gno", []byte("package main\nfunc main() {}\n")))
	assert.Contains(t, buf.String(), "<em>world</em>")
	assert.Contains(t, buf.String(), "chroma-")
	assert.NotContains(t, buf.String(), "gno-render-plaintext")
}

// renderTimed runs render and requires it to finish within limit.
func renderTimed(t *testing.T, limit time.Duration, render func(io.Writer) error) string {
	t.Helper()
	w := &bytes.Buffer{}
	start := time.Now()
	require.NoError(t, render(w))
	require.Less(t, time.Since(start), limit)
	return w.String()
}

func renderSourceTimed(t *testing.T, name, src string) string {
	t.Helper()
	out := renderTimed(t, 2*time.Second, func(w io.Writer) error { return newTestRenderer().RenderSource(w, name, []byte(src)) })
	// The time budget would also cut a slow lexer short, so check none ran.
	require.NotContains(t, out, "too slow to highlight", "%s must not reach a slow lexer", name)
	return out
}

func TestRenderer_RenderSource_Mod(t *testing.T) {
	// A module file line a regexp lexer would rescan at every slash.
	assert.Contains(t, renderSourceTimed(t, "gno.mod", "a"+strings.Repeat("/a", 10_000)+"!"), "a/a/a")
}

func TestRenderer_RenderSource_MarkdownFenceIsPlain(t *testing.T) {
	out := renderSourceTimed(t, "notes.md", "```apacheconf\n"+strings.Repeat("<", 20_000)+"\n```\n")
	assert.Contains(t, out, "&lt;&lt;&lt;")
}

func renderRealmFences(t *testing.T, src string) string {
	t.Helper()
	return renderTimed(t, 2*time.Second, func(w io.Writer) error {
		_, err := newTestRenderer().RenderRealm(w, &weburl.GnoURL{Path: "/r/test"}, []byte(src), RealmRenderContext{})
		return err
	})
}

// slowFenceBodies are shapes a highlighted lexer takes seconds on unbounded.
var slowFenceBodies = map[string]string{
	"go": strings.Repeat("/*a", 7_000),
	// Each quote stops at chroma's per-match timeout.
	"toml": strings.Repeat(`"`+strings.Repeat(`\`, 41), 8),
}

func TestRenderer_RenderRealm_SlowFencesStayBounded(t *testing.T) {
	cases := map[string]string{
		"apacheconf": "```apacheconf\n" + strings.Repeat("<", 20_000) + "\n```\n",
		"empty":      strings.Repeat("```go\n```\n", 80_000),
		// chroma would walk every hl_lines range on every line; ExtHighlight
		// ignores the attributes after a tag.
		"hl_lines": "```text {hl_lines=[" + strings.Repeat("1,", 100_000) + "1]}\n" + strings.Repeat("\n", 60_000) + "```\n",
	}
	for tag, body := range slowFenceBodies {
		cases[tag] = "```" + tag + "\n" + body + "\n```\n"
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) { renderRealmFences(t, src) })
	}
}

// A `~~~go` line in a doc comment reaches the doc renderer as a fence, its
// tab-indented lines as the body.
func TestRenderer_RenderDocumentation_SlowFencesStayBounded(t *testing.T) {
	for tag, body := range slowFenceBodies {
		t.Run(tag, func(t *testing.T) {
			renderTimed(t, 2*time.Second, func(w io.Writer) error {
				return newTestRenderer().RenderDocumentation(w, []byte("~~~"+tag+"\n\n\t"+body+"\n"))
			})
		})
	}
}

func TestRenderer_GoFenceIsHighlighted(t *testing.T) {
	out := renderRealmFences(t, "```go\nfunc F() {}\n```\n")
	assert.Contains(t, out, `<span class="chroma-kd">func</span>`)

	var doc bytes.Buffer
	require.NoError(t, newTestRenderer().RenderDocumentation(&doc, []byte("~~~go\nfunc F() {}\n~~~\n")))
	assert.Contains(t, doc.String(), `<span class="chroma-kd">func</span>`)
}

func TestRenderer_RenderRealm_FenceOutsideAllowlistIsPlain(t *testing.T) {
	out := renderRealmFences(t, "```apacheconf\n<Directory>\n```\n")
	assert.Contains(t, out, "<pre><code class=\"language-apacheconf\">&lt;Directory&gt;\n</code></pre>")
	assert.NotContains(t, out, "chroma-")
}

func TestRenderer_RenderDocumentation_FenceOutsideAllowlistIsPlain(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, newTestRenderer().RenderDocumentation(&out, []byte("~~~rust\nfn main() {}\n~~~\n")))
	// chroma-cl wraps one code line: the whole line in one span means the
	// plain lexer ran, not rust's.
	assert.Contains(t, out.String(), `<span class="chroma-cl">fn main() {}`)
}

// spendingFence is a toml fence whose first token outlasts the page budget,
// its tail a <script> the unlexed rest must still escape.
var spendingFence = "```toml\n" + slowFenceBodies["toml"] + "<script>\n```\n"

const goFence = "```go\nx := 1\n```\n"

func TestRenderer_RenderRealm_FencesPastBudgetArePlain(t *testing.T) {
	out := renderRealmFences(t, spendingFence+"\n"+goFence)
	// The first token, a quote, takes one match timeout, longer than the
	// budget, so the rest of the fence is unlexed text.
	assert.Contains(t, out, `<span class="chroma-err">&#34;</span>\`)
	assert.Equal(t, strings.Count(slowFenceBodies["toml"], `\`), strings.Count(out, `\`), "every byte of the toml body is written once, the rest past the deadline included")
	assert.Contains(t, out, "&lt;script&gt;")
	assert.NotContains(t, out, "<script>")
	assert.Contains(t, out, "<pre><code class=\"language-go\">x := 1\n</code></pre>", "the go fence is past the budget")
}

// A page's doc comments share one budget.
func TestRenderer_DocPageSharesTheBudget(t *testing.T) {
	page := newPageDocRenderer(newTestRenderer(), "/p/test", 0, time.Time{})
	var out bytes.Buffer
	require.NoError(t, page.RenderDocumentation(&out, []byte(spendingFence)))
	out.Reset()
	require.NoError(t, page.RenderDocumentation(&out, []byte(goFence)))
	assert.Contains(t, out.String(), "<pre><code>x := 1\n</code></pre>")
}

func TestRenderer_RenderSource_Toml(t *testing.T) {
	r := newTestRenderer()
	w := &bytes.Buffer{}
	src := []byte("[section]\nkey = 'value'\n")
	err := r.RenderSource(w, "foo.toml", src)
	require.NoError(t, err)
	assert.Contains(t, w.String(), "chroma-")
}

func TestRenderer_RenderSource_Unknown(t *testing.T) {
	r := newTestRenderer()
	w := &bytes.Buffer{}
	src := []byte("plain text\n")
	err := r.RenderSource(w, "foo.txt", src)
	require.NoError(t, err)
	assert.Contains(t, w.String(), "chroma-")
}

func TestRenderer_RenderSource_UnsupportedLexer(t *testing.T) {
	r := newTestRenderer()
	w := &bytes.Buffer{}
	src := []byte("plain text\n")
	err := r.RenderSource(w, "foo.unknownext", src)
	// Should not error, should use txt lexer
	require.NoError(t, err)
	assert.Contains(t, w.String(), "chroma-")
}

func TestRenderer_WriteChromaCSS(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name          string
		darkStyle     bool
		wantLightCSS  bool
		wantDarkScope bool
	}{
		{"success: default config outputs light and dark CSS", true, true, true},
		{"success: nil dark style outputs light CSS only", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := NewDefaultRenderConfig()
			if !tc.darkStyle {
				cfg.ChromaDarkStyle = nil
			}
			r := NewHTMLRenderer(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), cfg, nil)

			w := &bytes.Buffer{}
			err := r.WriteChromaCSS(w)
			require.NoError(t, err)

			css := w.String()
			assert.True(t, tc.wantLightCSS, "light CSS should always be present")
			assert.Contains(t, css, ".chroma-")

			if tc.wantDarkScope {
				_, dark, ok := strings.Cut(css, `[data-theme="dark"]`)
				require.True(t, ok)
				// Dark token rules target the class the HTML carries, and
				// leave the frame backgrounds to gnoweb.
				assert.Contains(t, dark, ".chroma-light .chroma-k ")
				assert.NotContains(t, dark, ".chroma-dark")
				assert.NotContains(t, dark, "PreWrapper")
				assert.NotContains(t, dark, "/* Background */")
			} else {
				assert.NotContains(t, css, `[data-theme="dark"]`)
			}
		})
	}

	t.Run("error: light CSS write failure", func(t *testing.T) {
		t.Parallel()

		r := newTestRenderer()
		err := r.WriteChromaCSS(&errWriter{err: errors.New("boom")})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "writing light chroma CSS")
	})

	t.Run("error: dark CSS WriteTo failure", func(t *testing.T) {
		t.Parallel()

		// Measure light CSS size by rendering without dark mode.
		lightCfg := NewDefaultRenderConfig()
		lightCfg.ChromaDarkStyle = nil
		lightR := NewHTMLRenderer(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), lightCfg, nil)
		var lightBuf bytes.Buffer
		require.NoError(t, lightR.WriteChromaCSS(&lightBuf))

		// Allow exactly the light CSS bytes, then fail on dark CSS WriteTo.
		r := newTestRenderer()
		err := r.WriteChromaCSS(&limitWriter{limit: lightBuf.Len()})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "writing dark chroma CSS")
	})
}
