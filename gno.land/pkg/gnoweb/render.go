package gnoweb

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	gopath "path"
	"strings"
	"time"

	"github.com/alecthomas/chroma/v2"
	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/components"
	md "github.com/gnolang/gno/gno.land/pkg/gnoweb/markdown"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/weburl"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// maxMarkdownRenderBytes caps the markdown fed to goldmark per render. Beyond
// this size the residual super-linear goldmark vectors (reference-flood,
// nested-lists) cost too much CPU (~8 s for 8 MiB), so the content is shown as
// plain text rather than parsed. It equals the client's maxRPCResponseSize
// today and holds on its own if that transport cap grows. RenderSource applies
// the same cap before chroma.
const maxMarkdownRenderBytes = 1 << 20 // 1 MiB

// maxSourceHighlightDuration is how long chroma may lex one source file, on a
// page with no deadline, before RenderSource serves it as plain text; one slow
// token can run past it.
const maxSourceHighlightDuration = time.Second

// plainTextNotice precedes a plain-text fallback so a visitor understands why
// the page is unstyled. It mirrors the markup ExtAlerts emits for a
// `[!WARNING]` block (markdown/ext_alert.go) so it inherits gnoweb's alert
// styling and icon. Static, no user-supplied content. A copy button leaves it out
// of what it copies.
func plainTextNotice(title, body string) string {
	return `<details class="gno-alert gno-alert-warning" data-copy-exclude open>
<summary>
<svg><use href="#ico-warning"></use></svg>` + title + `<svg><use href="#ico-arrow"></use></svg>
</summary>
<div>
<p>` + body + `</p>
</div>
</details>
`
}

var (
	// oversizeNotice explains input over maxMarkdownRenderBytes, or a render
	// past maxRenderOutputBytes.
	oversizeNotice = plainTextNotice("Content too large to render",
		"This content exceeds the render limit and is shown as plain text below.")
	// slowHighlightNotice explains a source file under the size cap that
	// chroma took longer than maxSourceHighlightDuration to lex.
	slowHighlightNotice = plainTextNotice("Content too slow to highlight",
		"Highlighting this file exceeded the time limit, so it is shown as plain text below.")
	// slowRenderNotice explains a page whose doc comments and signatures ran
	// past its deadline.
	slowRenderNotice = plainTextNotice("Content too slow to render",
		"Rendering this page's documentation exceeded the time limit, so the rest is shown as plain text below.")
)

// writePlainText writes src as HTML-escaped plain text, under notice when it
// is not empty. html.EscapeString keeps the (user-controlled) content from
// being reflected as live markup.
func writePlainText(w io.Writer, notice string, src []byte) error {
	if _, err := io.WriteString(w, notice+`<pre class="gno-render-plaintext">`+html.EscapeString(string(src))+`</pre>`); err != nil {
		return fmt.Errorf("write plain-text fallback: %w", err)
	}
	return nil
}

// maxRenderOutputBytes caps the HTML of one render. No markdown file in the tree
// renders past 276 KB, while the largest .gno, unicode/tables.gno, highlights
// from 210 KB to 4.2 MB, so a source file twice its size shows as plain text.
// 16 MiB would only double what one request may hold.
const maxRenderOutputBytes = 8 << 20 // 8 MiB

// errRenderOutputCap is the panic value cappedBuffer raises past its cap.
var errRenderOutputCap = errors.New("render output exceeds maxRenderOutputBytes")

// cappedBuffer panics past its cap, since only a panic stops goldmark's walk:
// past a write error it keeps highlighting, 2 to 3 times slower on code blocks.
// buf is not embedded, so bufio finds no WriteString.
type cappedBuffer struct {
	buf  bytes.Buffer
	left int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.left {
		panic(errRenderOutputCap)
	}
	b.left -= len(p)
	return b.buf.Write(p)
}

// renderCapped copies what render writes to w, or writes nothing and reports
// true once render passes limit bytes. Other panics propagate.
func renderCapped(w io.Writer, limit int, render func(*cappedBuffer) error) (fellBack bool, err error) {
	buf := cappedBuffer{left: limit}
	defer func() {
		if r := recover(); r != nil {
			if r != errRenderOutputCap { //nolint:errorlint // sentinel panic value, compared by identity
				panic(r)
			}
			fellBack = true
		}
	}()
	if err := render(&buf); err != nil {
		return false, err
	}
	_, err = buf.buf.WriteTo(w)
	return false, err
}

// Renderer defines the interface for rendering realms, source files, and
// doc-context markdown (function/type/package documentation).
type Renderer interface {
	RenderRealm(w io.Writer, u *weburl.GnoURL, src []byte, ctx RealmRenderContext) (md.RealmMeta, error)
	RenderSource(w io.Writer, name string, src []byte) error
	// RenderDocumentation renders doc-context markdown (from vm/qdoc) to HTML.
	// Fenced and indented code blocks are wrapped in collapsible <details>
	// with Chroma highlighting while the page's highlight budget lasts. HTML
	// escaping is delegated to Goldmark.
	RenderDocumentation(w io.Writer, src []byte) error
}

// RealmRenderContext holds context information for rendering realms
type RealmRenderContext struct {
	ChainId string
	Remote  string
	Domain  string
	// Links says which links of the document search engines may follow.
	Links md.LinkPolicy
	// File names the rendered file, a README, on the log line of a render past
	// maxRenderOutputBytes; empty for a realm's Render output.
	File string
}

// HTMLRenderer implements the Renderer interface for HTML output.
type HTMLRenderer struct {
	logger *slog.Logger
	cfg    *RenderConfig
	client ClientAdapter

	gm              goldmark.Markdown // realm context
	documentationGM goldmark.Markdown // doc context
	ch              *chromahtml.Formatter
}

func NewHTMLRenderer(logger *slog.Logger, cfg RenderConfig, client ClientAdapter) *HTMLRenderer {
	// NewRouter has already rejected an invalid gateway. Knowing neither the
	// chain domain nor the canonical origin, this only drops a direct
	// caller's malformed one, rather than rendering it as a relative URL.
	gateway, err := normalizeIPFSGateway(cfg.IPFSGateway, "", "")
	if err != nil {
		logger.Warn("ignoring invalid IPFS gateway", "error", err) // not the value: it may carry a secret
	}
	cfg.IPFSGateway = gateway

	formatter := chromahtml.New(cfg.ChromaOptions...)
	// Each renderer gets its own parser: goldmark's cannot be reused once it has parsed.
	gmOpts := append([]goldmark.Option{goldmark.WithParser(md.NewParser())}, cfg.GoldmarkOptions...)
	gmOpts = append(gmOpts, goldmark.WithExtensions(
		md.ExtHighlight(formatter, cfg.ChromaStyle),
		md.ExtLabelValue,
	))

	// Doc-context renderer. ExtDocHeadingIDs consumes the Pandoc-style
	// `{#id}` heading suffixes emitted by gnovm/pkg/doc; ExtCodeExpand wraps
	// fenced code blocks in collapsible <details>.
	docOpts := []goldmark.Option{
		goldmark.WithParser(md.NewParser()),
		goldmark.WithExtensions(
			md.ExtCodeExpand(formatter, cfg.ChromaStyle),
			md.ExtEmphasis, // bound emphasis-parsing cost (yuin/goldmark#555)
			md.ExtLinkRefDefs,
			md.ExtDocLinks,
			md.ExtLabelValue,
			md.ExtDocHeadingIDs, // not parser.WithAttribute, whose attribute step is quadratic
		),
	}

	return &HTMLRenderer{
		logger:          logger,
		cfg:             &cfg,
		client:          client,
		gm:              goldmark.New(gmOpts...),
		documentationGM: goldmark.New(docOpts...),
		ch:              formatter,
	}
}

// RenderRealm renders a realm to HTML and returns what the document says
// about itself: its table of contents, its heading and its summary.
func (r *HTMLRenderer) RenderRealm(w io.Writer, u *weburl.GnoURL, src []byte, ctx RealmRenderContext) (md.RealmMeta, error) {
	// Input past maxMarkdownRenderBytes never reaches goldmark, whose
	// super-linear parse paths are the cost being avoided.
	if len(src) > maxMarkdownRenderBytes {
		return md.RealmMeta{}, writePlainText(w, oversizeNotice, src)
	}

	var mdctx md.GnoContext
	mdctx.GnoURL = u
	mdctx.ChainId = ctx.ChainId
	mdctx.Remote = ctx.Remote
	mdctx.Domain = ctx.Domain
	mdctx.Links = ctx.Links
	mdctx.IPFSGateway = r.cfg.IPFSGateway

	pctx := md.NewGnoParserContext(mdctx)

	// Use Goldmark for Markdown parsing
	doc := r.gm.Parser().Parse(text.NewReader(src), parser.WithContext(pctx))
	var toc md.Toc
	fellBack, err := renderCapped(w, maxRenderOutputBytes, func(out *cappedBuffer) error {
		if err := r.gm.Renderer().Render(out, src, doc); err != nil {
			return err
		}
		var tocErr error
		if toc, tocErr = md.TocInspect(doc, src, md.TocOptions{MaxDepth: 6, MinDepth: 2}); tocErr != nil {
			r.logger.Warn("unable to inspect for TOC elements", "error", tocErr)
		}
		// The table of contents shows beside the article, so it is charged to
		// the same cap, then cut from the buffer.
		n := out.buf.Len()
		defer out.buf.Truncate(n)
		return components.NewTemplateComponent("ui/toc_realm", &components.RealmTOCData{Items: toc.Items}).Render(out)
	})
	if err != nil {
		return md.RealmMeta{}, fmt.Errorf("unable to render markdown at path %q: %w", u.Path, err)
	}
	if fellBack {
		r.logCapped(gopath.Join(u.Path, ctx.File), src)
		return md.RealmMeta{}, writePlainText(w, oversizeNotice, src)
	}

	meta := md.RealmMeta{Toc: toc}
	meta.Title, meta.Description = md.Lead(doc, src)
	return meta, nil
}

// RenderSource renders a source file into HTML with syntax highlighting based on its extension.
func (r *HTMLRenderer) RenderSource(w io.Writer, name string, src []byte) error {
	return newDocPage(r, name, 0).RenderSource(w, name, src)
}

// errSlowHighlight reports that formatSource passed its deadline and wrote
// nothing.
var errSlowHighlight = errors.New("source highlighting past its deadline")

// formatSource highlights src, or returns errSlowHighlight once lexing passes
// deadline.
func (r *HTMLRenderer) formatSource(w io.Writer, name string, src []byte, deadline time.Time) error {
	var lexer chroma.Lexer

	// Determine the lexer to be used based on the file extension.
	switch strings.ToLower(gopath.Ext(name)) {
	case ".gno":
		lexer = lexers.Get("go")
	case ".toml":
		lexer = lexers.Get("toml")
	default:
		// Plain text, .md included: chroma's markdown lexer highlights each
		// fence with whatever lexer its tag names, most of them quadratic.
		lexer = lexers.Get("txt")
	}

	if lexer == nil {
		return fmt.Errorf("unsupported lexer for file %q", name)
	}

	iterator, err := lexer.Tokenise(nil, string(src))
	if err != nil {
		return fmt.Errorf("unable to tokenise %q: %w", name, err)
	}

	// The iterator lexes lazily, so checking the clock between tokens stops a
	// slow lexer one token past the deadline.
	var tokens []chroma.Token
	for token := range iterator.Stdlib() {
		if time.Now().After(deadline) {
			return errSlowHighlight
		}
		tokens = append(tokens, token)
	}

	if err := r.ch.Format(w, r.cfg.ChromaStyle, chroma.Literator(tokens...)); err != nil {
		return fmt.Errorf("unable to format source file %q: %w", name, err)
	}

	return nil
}

// RenderDocumentation writes the HTML representation of doc-context markdown
// to w. HTML escaping is delegated to Goldmark.
func (r *HTMLRenderer) RenderDocumentation(w io.Writer, src []byte) error {
	return newDocPage(r, "", 0).RenderDocumentation(w, src)
}

// pageDocRenderer renders the doc comments, signatures and cards of one page
// against one maxRenderOutputBytes budget and, when it has one, a deadline. It
// is built per request and used sequentially.
type pageDocRenderer struct {
	*HTMLRenderer
	path            string    // logged when a budget runs out
	left            int       // bytes the page may still write
	deadline        time.Time // zero sets no time limit
	spent           bool      // later doc comments and signatures are plain text
	noticed         string
	highlightBudget *md.HighlightBudget // shared by the page's code blocks
}

// newPageDocRenderer returns r with the page budget left after used bytes, its
// doc comments and signatures past deadline served as plain text. A Renderer
// that is not an *HTMLRenderer gets no byte budget, and only its deadline.
func newPageDocRenderer(r Renderer, path string, used int, deadline time.Time) Renderer {
	base, ok := r.(*HTMLRenderer)
	switch {
	case ok:
		p := newDocPage(base, path, used)
		p.deadline = deadline
		return p
	case deadline.IsZero():
		return r
	default:
		return deadlineRenderer{r, deadline}
	}
}

// errPastDeadline is what deadlineRenderer returns once its deadline has passed.
var errPastDeadline = errors.New("page render deadline passed")

// deadlineRenderer refuses every doc comment and signature once deadline has
// passed, so the overview writes the rest of them HTML-escaped.
type deadlineRenderer struct {
	Renderer
	deadline time.Time
}

func (r deadlineRenderer) RenderSource(w io.Writer, name string, src []byte) error {
	if time.Now().After(r.deadline) {
		return errPastDeadline
	}
	return r.Renderer.RenderSource(w, name, src)
}

func (r deadlineRenderer) RenderDocumentation(w io.Writer, src []byte) error {
	if time.Now().After(r.deadline) {
		return errPastDeadline
	}
	return r.Renderer.RenderDocumentation(w, src)
}

func newDocPage(r *HTMLRenderer, path string, used int) *pageDocRenderer {
	return &pageDocRenderer{HTMLRenderer: r, path: path, left: maxRenderOutputBytes - used, highlightBudget: md.NewHighlightBudget()}
}

func (p *pageDocRenderer) RenderDocumentation(w io.Writer, src []byte) error {
	if len(src) == 0 {
		return nil
	}
	if len(src) > maxMarkdownRenderBytes {
		return p.writePlain(w, oversizeNotice, src)
	}
	return p.render(w, src, func(out *cappedBuffer) error {
		pctx := md.WithReferenceBudget(md.WithHighlightBudget(parser.NewContext(), p.highlightBudget))
		return p.documentationGM.Convert(src, out, parser.WithContext(pctx))
	})
}

func (p *pageDocRenderer) RenderSource(w io.Writer, name string, src []byte) error {
	// Input past maxMarkdownRenderBytes never reaches chroma either.
	if len(src) > maxMarkdownRenderBytes {
		return p.writePlain(w, oversizeNotice, src)
	}
	return p.render(w, src, func(out *cappedBuffer) error { return p.highlight(out, name, src) })
}

func (p *pageDocRenderer) highlight(w io.Writer, name string, src []byte) error {
	deadline := p.deadline
	if deadline.IsZero() {
		deadline = time.Now().Add(maxSourceHighlightDuration)
	}
	return p.formatSource(w, name, src, deadline)
}

// render writes what fn renders, charged to the page. A render past what is left
// spends the rest, so no later one renders up to the remainder only to fall back;
// one finding nothing left, a README having used it, spends it too. Either logs.
// So does a render past the page's deadline, checked before fn and, for a
// signature, by chroma between tokens.
func (p *pageDocRenderer) render(w io.Writer, src []byte, fn func(*cappedBuffer) error) error {
	if p.spent {
		return p.writePlain(w, "", src)
	}

	if !p.deadline.IsZero() && time.Now().After(p.deadline) {
		return p.spendOnDeadline(w, src)
	}

	if p.left > 0 {
		cw := countingWriter{w: w}
		fellBack, err := renderCapped(&cw, p.left, fn)
		p.left -= cw.n
		switch {
		case errors.Is(err, errSlowHighlight) && !p.deadline.IsZero():
			return p.spendOnDeadline(w, src)
		case errors.Is(err, errSlowHighlight):
			return p.writePlain(w, slowHighlightNotice, src)
		case !fellBack:
			return err
		}
	}

	p.spent = true
	p.logCapped(p.path, src)
	return p.writePlain(w, oversizeNotice, src)
}

// spendOnDeadline serves src and the page's later doc comments and signatures
// as plain text, and logs it.
func (p *pageDocRenderer) spendOnDeadline(w io.Writer, src []byte) error {
	p.spent = true
	p.logger.Warn("render deadline passed, serving plain text", "path", p.path)
	return p.writePlain(w, slowRenderNotice, src)
}

// renderPart writes what fn renders for a part of the page that is not
// markdown, a template card, charged to r's page budget when r has one. held is
// what the part embeds that the page was already charged for, and beside what
// the part adds elsewhere on the page, charged with it. It reports false,
// writing nothing, when the part passes what is left.
func renderPart(r Renderer, w io.Writer, held, beside int, fn func(io.Writer) error) (bool, error) {
	p, ok := r.(*pageDocRenderer)
	if !ok {
		return true, fn(w)
	}
	cw := countingWriter{w: w}
	fellBack, err := renderCapped(&cw, p.left+held-beside, func(out *cappedBuffer) error { return fn(out) })
	if fellBack {
		p.logger.Warn("render output past maxRenderOutputBytes, part left out", "path", p.path)
	}
	if fellBack || err != nil {
		return false, err
	}
	p.left -= cw.n - held + beside
	return true, nil
}

// writePlain writes src as plain text charged to the page, under notice unless
// it is the last notice the page wrote.
func (p *pageDocRenderer) writePlain(w io.Writer, notice string, src []byte) error {
	cw := countingWriter{w: w}
	if notice == p.noticed {
		notice = ""
	} else if notice != "" {
		p.noticed = notice
	}
	err := writePlainText(&cw, notice, src)
	p.left -= cw.n
	return err
}

// logCapped records a render that passed maxRenderOutputBytes, so how often real
// pages reach the cap can be read off the logs.
func (r *HTMLRenderer) logCapped(path string, src []byte) {
	r.logger.Warn("render output past maxRenderOutputBytes, serving plain text", "path", path, "len", len(src))
}

type countingWriter struct {
	w io.Writer
	n int
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += n
	return n, err
}

// WriteChromaCSS writes the CSS for syntax highlighting to the provided writer.
// It outputs the light theme by default and, if configured, the dark theme
// scoped under [data-theme="dark"] using CSS nesting.
func (r *HTMLRenderer) WriteChromaCSS(w io.Writer) error {
	if err := r.ch.WriteCSS(w, r.cfg.ChromaStyle); err != nil {
		return fmt.Errorf("writing light chroma CSS: %w", err)
	}

	if r.cfg.ChromaDarkStyle != nil {
		var buf bytes.Buffer
		buf.WriteString("\n[data-theme=\"dark\"] {\n")
		var dark bytes.Buffer
		if err := r.ch.WriteCSS(&dark, r.cfg.ChromaDarkStyle); err != nil {
			return fmt.Errorf("writing dark chroma CSS: %w", err)
		}
		// The highlighted HTML always carries the light style's mode class,
		// so the dark rules must target it too, or [data-theme="dark"] keeps
		// the light palette (unreadable on a dark background). The wrapper
		// and background rules are dropped: gnoweb paints the code frames.
		for _, line := range bytes.SplitAfter(dark.Bytes(), []byte("\n")) {
			if bytes.HasPrefix(line, []byte("/* PreWrapper */")) || bytes.HasPrefix(line, []byte("/* Background */")) {
				continue
			}
			buf.Write(bytes.ReplaceAll(line, []byte(".chroma-dark"), []byte(".chroma-light")))
		}
		buf.WriteString("}\n")
		if _, err := buf.WriteTo(w); err != nil {
			return fmt.Errorf("writing dark chroma CSS: %w", err)
		}
	}

	return nil
}
