// Package markdown — gno-foreign extension.
//
// `<gno-foreign>` is a render-time sandbox primitive for foreign-built
// markdown (markdown returned by an interface method, fetched from a
// foreign realm, etc.). The body is collected verbatim by the outer
// parser (opaque to all other block parsers thanks to the
// load-bearing `parser.Continue` (no HasChildren) invariant) and
// rendered inside its own goldmark instance with structural
// extensions selectively loaded.
//
// IMPORTANT — realms MUST emit this block via the
// p/nt/markdown/foreign helper (foreign.Foreign / ForeignWithLabel),
// never by hand-assembling the `<gno-foreign>`…`</gno-foreign>`
// envelope. The body scan here is line-based and CommonMark-structure-
// blind: it does not skip fenced/indented code or HTML blocks, so a
// `</gno-foreign>` line inside body code would close the block early,
// and a foreign opener emitted without a preceding blank line can be
// absorbed into an adjacent block (e.g. a `<gno-columns>`). The helper
// neutralizes every body sentinel and blank-line-frames the opener,
// which is what makes the sandbox safe; hand-built envelopes do not.
package markdown

import (
	"bytes"
	"fmt"
	htmlpkg "html"

	chainmd "github.com/gnolang/gno/gnovm/stdlibs/chain/markdown"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// KindGnoForeign is the node kind for ForeignNode.
var KindGnoForeign = ast.NewNodeKind("GnoForeign")

// MaxGnoForeignBlocksPerConvert is the maximum number of foreign blocks
// admitted during one Convert call, including blocks in nested renders.
// The value comes from the chain/markdown native so that this limit and
// the value realms read through markdown.MaxForeignBlocksPerConvert()
// always agree.
var MaxGnoForeignBlocksPerConvert = chainmd.MaxForeignBlocksPerConvert()

type foreignBlockCounter struct {
	count int
}

// gnoForeignBlockKey identifies the foreign block budget shared by all
// parser contexts in one Convert call.
var gnoForeignBlockKey = parser.NewContextKey()

// ForeignNode is the AST node for a `<gno-foreign>` block. The body
// bytes are collected verbatim by the outer parser and handed to an
// inner goldmark instance at render time.
type ForeignNode struct {
	ast.BaseBlock
	// Body is the accumulated verbatim bytes between the opener and
	// the matching close tag (inclusive of any line terminators).
	Body []byte
	// Label is the optional label string (v1: always "external
	// content"; attribute parsing deferred to a future PR).
	Label string
	// DepthAtParse is the gnoNestDepth value AFTER this block's Push
	// fired during Open. The renderer reads it back to seed the
	// inner instance's parser.Context — goldmark's renderer signature
	// does not carry parser.Context, so the value travels via this
	// AST-node field.
	DepthAtParse int
	// blockCounter is the foreign block budget shared with nested renders.
	blockCounter *foreignBlockCounter
	// icons is the <gno-icon> budget, shared with nested renders the same way.
	icons *iconBudget
	// tables is the table-cell budget, shared the same way.
	tables *tableBudget
	// references is the reference-link budget, shared the same way.
	references *referenceBudget
	// GnoCtx is the render context (GnoURL, chain id, …) captured at
	// parse time. The renderer rebuilds the inner instance's
	// parser.Context from it so links inside the sandbox get the same
	// URL-aware, dangerous-URL-guarded treatment as top-level content
	// (an empty context makes the link transformer no-op, leaving
	// autolinks like `<javascript:…>` unsanitized). Travels via the
	// node for the same reason as DepthAtParse.
	GnoCtx GnoContext
	// Closed is true if the outer parser saw a matching close tag
	// before EOF. False if the AST transformer had to synth-close
	// the node. The renderer treats both the same way.
	Closed bool
	// framingDepth is the local body-framing counter — NOT the
	// shared gnoNestDepth. It is incremented for every inner
	// `<gno-foreign>` literal encountered in the body bytes and
	// decremented for every `</gno-foreign>` literal; only when it
	// is zero does a `</gno-foreign>` close the outer block. This
	// keeps nested-looking close tags inside the body from
	// terminating the outer block prematurely.
	framingDepth int
	// stripped marks a block that was refused by the block-count or
	// nesting-depth cap. Such a node still OPENS (so it consumes its
	// body opaquely without retaining it and the opener never falls
	// through to the outer raw-HTML block parser — which, under WithUnsafe, would render
	// the unescaped body as live HTML), but it does NOT Push/Pop the
	// depth counter and the renderer emits a "budget exceeded" comment
	// instead of the inner render.
	stripped bool
}

// Dump implements ast.Node.
func (n *ForeignNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{
		"depth_at_parse": fmt.Sprintf("%d", n.DepthAtParse),
		"closed":         fmt.Sprintf("%t", n.Closed),
		"body_len":       fmt.Sprintf("%d", len(n.Body)),
	}, nil)
}

// Kind implements ast.Node.
func (*ForeignNode) Kind() ast.NodeKind { return KindGnoForeign }

// ----- tag recognition -----

type foreignTagKind int

const (
	foreignTagNone foreignTagKind = iota
	foreignTagOpen
	foreignTagClose
)

// parseForeignLineTag returns foreignTagOpen / foreignTagClose if the
// line (after trim) is exactly `<gno-foreign>`, `</gno-foreign>`, or
// `<gno-foreign label="…">` (opener only). The label value is
// returned alongside the open kind; close tags and bare openers
// return an empty label.
//
// An opener with any attribute other than `label` returns
// foreignTagNone; a repeated `label` keeps its first value, as the
// tokenizer drops a repeated attribute name. Unsupported forms fail closed
// (fall through to raw HTML → safe-mode strip) instead of being
// misinterpreted. A close tag closes whatever its attributes.
func parseForeignLineTag(line []byte) (foreignTagKind, string) {
	kind, labelled := scanForeignLineTag(line)
	if !labelled {
		return kind, ""
	}
	// Only the label's value needs the tokenizer, which decodes its entities.
	toks, err := ParseHTMLTokens(bytes.NewReader(line))
	if err != nil || len(toks) != 1 || len(toks[0].Attr) != 1 {
		return foreignTagNone, ""
	}
	return foreignTagOpen, toks[0].Attr[0].Val
}

var (
	foreignOpenPrefix  = []byte("<gno-foreign")
	foreignClosePrefix = []byte("</gno-foreign")
)

// scanForeignLineTag returns the tag kind parseForeignLineTag gives line, and
// whether an opener carries a label, without allocating: Continue runs it on
// every body line. It reads line as golang.org/x/net/html does, which keeps no
// attribute on an end tag, and drops a last tag the line ends inside of.
//
// CASE-INSENSITIVE, as golang.org/x/net/html lowercases tag and attribute
// names: `<GNO-FOREIGN>` / `<Gno-Foreign>` are tags too. This matches the
// sibling gno-* extensions (ext_columns.go does the same). The realm-side
// escaper (foreign.isForeignSentinelLine) MUST mirror this case-folding; a
// case-variant sentinel left unescaped in foreign body bytes would otherwise
// be recognized here and break the sandbox boundary. Do NOT change this to a
// case-sensitive compare in isolation — the escaper and parser can't be kept
// in lockstep across the Gno/Go boundary, so case-insensitive is the safer
// shared invariant.
func scanForeignLineTag(line []byte) (kind foreignTagKind, labelled bool) {
	kind, prefix := foreignTagOpen, foreignOpenPrefix
	if len(line) > 1 && line[1] == '/' {
		kind, prefix = foreignTagClose, foreignClosePrefix
	}
	if !hasHTMLTagPrefix(line, prefix) {
		return foreignTagNone, false
	}
	labelEnd := -1 // end of the label's value, once the label is kept
	i := skipHTMLSpace(line, len(prefix))
	for i < len(line) && line[i] != '>' {
		keyEnd, valEnd, next := readHTMLAttr(line, i)
		// A start tag keeps each named attribute once; one other than the
		// label makes the line no tag.
		if kind == foreignTagOpen && keyEnd > i {
			if !bytes.EqualFold(line[i:keyEnd], []byte("label")) {
				return foreignTagNone, false
			}
			if labelEnd < 0 {
				labelEnd = valEnd
			}
		}
		i = skipHTMLSpace(line, next)
	}
	if i == len(line) || !isUnclosedHTMLTag(line[i+1:]) {
		return foreignTagNone, false // unclosed, or a second token follows
	}
	if kind == foreignTagClose {
		return foreignTagClose, false
	}
	// x/net/html's self-closing test: a `/` before the `>` that does not end
	// the kept attribute's value.
	if line[i-1] == '/' && (labelEnd < 0 || i-1 != labelEnd-1) {
		return foreignTagNone, false
	}
	return foreignTagOpen, labelEnd >= 0
}

// ----- block parser -----

type foreignParser struct{}

var _ parser.BlockParser = (*foreignParser)(nil)

func (*foreignParser) Trigger() []byte { return []byte{'<'} }

func (*foreignParser) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, _ := reader.PeekLine()
	kind, label := parseForeignLineTag(trimTagLine(line))
	if kind != foreignTagOpen {
		return nil, parser.NoChildren
	}

	// The budget limits all foreign blocks admitted during this Convert call.
	// The block cap is checked before the depth push so a block that exceeds
	// the budget does not consume depth.
	counter, _ := pc.Get(gnoForeignBlockKey).(*foreignBlockCounter)
	if counter == nil {
		counter = &foreignBlockCounter{}
		pc.Set(gnoForeignBlockKey, counter)
	}
	if counter.count >= MaxGnoForeignBlocksPerConvert {
		// A stripped node keeps refused content opaque to the outer HTML parser.
		reader.AdvanceToEOL()
		return &ForeignNode{stripped: true}, parser.NoChildren
	}

	// The nesting cap spans all structural Gno blocks.
	depthBefore := Get(pc)
	if !Push(pc) {
		reader.AdvanceToEOL()
		return &ForeignNode{stripped: true}, parser.NoChildren
	}

	counter.count++
	reader.AdvanceToEOL()

	// Label stays empty when the opener carries no label attribute; the
	// renderer then omits the label strip entirely (no default text).
	node := &ForeignNode{
		Label:        label,
		DepthAtParse: depthBefore + 1,
		blockCounter: counter,
		icons:        getIconBudget(pc),
		tables:       getTableBudget(pc),
		references:   getReferenceBudget(pc),
		GnoCtx:       getGnoContext(pc),
	}
	// parser.NoChildren — load-bearing opacity invariant: the body must
	// stay opaque to every other block parser.
	return node, parser.NoChildren
}

func (*foreignParser) Continue(n ast.Node, reader text.Reader, pc parser.Context) parser.State {
	fn := n.(*ForeignNode)
	line, _ := reader.PeekLine()
	if len(line) == 0 {
		// EOF: close the block. Mark Closed so the AST transformer's
		// defensive synth-close path is a no-op and doesn't double-Pop
		// the depth counter (goldmark calls parser.Close on every
		// opened block at EOF — see foreignASTTransformer.Transform).
		fn.Closed = true
		return parser.Close
	}

	kind, _ := scanForeignLineTag(trimTagLine(line))
	switch kind {
	case foreignTagOpen:
		// Inner opener — opaque to outer parsing, increment body
		// framing depth so the matching inner close doesn't close
		// the outer block.
		fn.framingDepth++

	case foreignTagClose:
		if fn.framingDepth == 0 {
			// Outer close — consume the line and close the block.
			fn.Closed = true
			reader.AdvanceToEOL()
			return parser.Close
		}
		// Inner close — pairs with an inner open, still inside the body.
		fn.framingDepth--
	}

	// Accepted nodes collect body lines verbatim, including trailing newlines.
	// Stripped nodes only consume them. No other block parser sees these lines.
	if !fn.stripped {
		fn.Body = append(fn.Body, line...)
	}
	reader.AdvanceToEOL()
	return parser.Continue | parser.NoChildren
}

func (*foreignParser) Close(n ast.Node, _ text.Reader, pc parser.Context) {
	// Pop the depth counter on Close, but NOT for cap-refused stripped
	// nodes — those never Push'd, so popping would underflow. Every
	// non-stripped Close pairs with a prior successful Push. The AST
	// transformer's synth-close path Pops for nodes that never reached
	// a Close because the outer parser hit EOF (also skipping stripped).
	if !n.(*ForeignNode).stripped {
		Pop(pc)
	}
}

// CanInterruptParagraph: false. Per CM §4.6, Type-7 HTML blocks
// cannot interrupt paragraphs — and `<gno-foreign>` matches Type-7.
// Realm authors MUST emit a blank line before the opener (this is
// Bulletproof Required #2; the helper at p/nt/md/foreign.gno does
// so automatically by writing `\n\n<gno-foreign>\n`).
func (*foreignParser) CanInterruptParagraph() bool { return false }

// CanAcceptIndentedLine: false. The opener must appear at column 0-3.
// 4+ space indent makes the line an indented code block per CM §4.4
// before any block parser's trigger byte is consulted.
func (*foreignParser) CanAcceptIndentedLine() bool { return false }

// ----- AST transformer -----

type foreignASTTransformer struct{}

// Transform walks the document POST-ORDER as defense-in-depth: in
// practice, every successfully-opened ForeignNode reaches
// foreignParser.Close (goldmark calls Close on every opened block at
// EOF), and both the normal-close and EOF-close paths in Continue
// set fn.Closed = true before returning parser.Close. So this loop
// never finds a !Closed node in well-behaved goldmark runs and the
// Pop here is dead code under normal operation. The Pop remains as a
// belt-and-suspenders guard against a hypothetical goldmark contract
// violation; LIFO post-order ensures correct ordering if it ever
// fires.
//
// Block-count counter is NOT decremented — see comment on
// foreignParser.Open.
func (*foreignASTTransformer) Transform(doc *ast.Document, _ text.Reader, pc parser.Context) {
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			return ast.WalkContinue, nil
		}
		fn, ok := n.(*ForeignNode)
		if !ok || fn.Closed {
			return ast.WalkContinue, nil
		}
		fn.Closed = true
		if !fn.stripped {
			Pop(pc)
		}
		return ast.WalkContinue, nil
	})
}

// ----- renderer -----

type foreignRendererHTML struct {
	imgValidator ImageValidatorFunc
}

// RegisterFuncs implements renderer.NodeRenderer.
func (r *foreignRendererHTML) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(KindGnoForeign, r.renderForeign)
}

func (r *foreignRendererHTML) renderForeign(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n, ok := node.(*ForeignNode)
	if !ok {
		return ast.WalkContinue, nil
	}

	// Cap-refused block: its body was consumed opaquely (so it never
	// reached the outer raw-HTML parser); emit a marker and render
	// nothing of it. Skips the inner instance entirely, preserving the
	// per-Convert work bound.
	if n.stripped {
		fmt.Fprintln(w, "<!-- gno-foreign: render budget exceeded; content omitted -->")
		return ast.WalkSkipChildren, nil
	}

	// An empty label renders no label strip and no aria-label — the box
	// is just an unlabeled group. A non-empty label (e.g. from
	// ForeignWithLabel) renders both the visible strip and the
	// accessible name. No "external content" default.
	if label := n.Label; label != "" {
		escLabel := htmlpkg.EscapeString(label)
		fmt.Fprintf(w, "<div class=\"gno-foreign\" role=\"group\" aria-label=\"%s\">\n", escLabel)
		fmt.Fprintf(w, "<div class=\"gno-foreign__label\">%s</div>\n", escLabel)
	} else {
		fmt.Fprintln(w, `<div class="gno-foreign" role="group">`)
	}
	fmt.Fprintln(w, `<div class="gno-foreign__body">`)

	// Inner goldmark instance: built per-render (NOT a package-level
	// singleton) so each foreign block gets isolated parser/renderer
	// state.
	innerGM := buildInnerForeignMarkdown(r.imgValidator)
	// Rebuild the render context (GnoURL, chain id, …) so the inner
	// instance's link transformer runs and applies dangerous-URL
	// guards / rel attributes — without it, autolinks such as
	// `<javascript:…>` render as live hrefs inside the sandbox.
	innerCtx := NewGnoParserContext(n.GnoCtx)
	innerCtx.Set(gnoForeignBlockKey, n.blockCounter)
	innerCtx.Set(iconBudgetKey, n.icons)
	innerCtx.Set(tableBudgetKey, n.tables)
	innerCtx.Set(referenceBudgetKey, n.references)
	// Flag the inner context as a foreign/untrusted origin so links
	// inside the sandbox render as user-generated content (rel="ugc",
	// no first-party tx/internal trust icons) and cannot borrow the
	// host realm's link chrome. See markForeignOrigin / getLinkIcons.
	// Unlike GnoCtx/DepthAtParse (parse-time state stashed on the node
	// and rebuilt here), this is set directly on innerCtx because it is
	// a constant for every inner instance — there is nothing to capture.
	markForeignOrigin(innerCtx)
	// The inner context preserves the outer nesting depth and foreign block budget.
	Seed(innerCtx, n.DepthAtParse)
	if err := innerGM.Convert(n.Body, w, parser.WithContext(innerCtx)); err != nil {
		// Inner parse/render failure: surface as a stripped HTML
		// comment rather than aborting the outer render. The body
		// bytes came from foreign-controlled markdown; a parse
		// error here means malformed input, not a bug in the outer
		// pipeline.
		fmt.Fprintf(w, "<!-- gno-foreign inner render error: %s -->",
			htmlpkg.EscapeString(err.Error()))
	}

	fmt.Fprintln(w, "</div>")
	fmt.Fprintln(w, "</div>")
	return ast.WalkSkipChildren, nil
}

// buildInnerForeignMarkdown assembles a goldmark instance for
// rendering opaque `<gno-foreign>` body bytes. Called fresh per
// render (NOT a package-level singleton) so each foreign block
// gets isolated parser/renderer state.
//
// Loaded extensions: the GFM content extensions production gnoweb
// loads (Strikethrough, Table, Footnote, TaskList — see
// render_config.go) so user content renders identically inside the
// sandbox as it would at top level, plus the structural gno-*
// extensions that exist today (foreign, columns, frame, alert), the link
// extension, mentions, and icons (static allowlisted glyphs). Image
// validator is wired through if non-nil. Diagrams (ExtMermaid) are not
// loaded: a ```mermaid fence in the sandbox stays a code block.
//
// Mentions are loaded: a `@user`/`g1…` mention resolves to a system-
// built /u/<name> link (the author cannot choose the destination), so it
// is NOT subject to the untrusted-link treatment and keeps its normal
// user chrome inside the sandbox. Ordinary author-chosen foreign links
// are still marked untrusted — see linkTransformer / mentionLinkAttr.
//
// The GFM four are content-only (no raw HTML, no scripting); safe mode
// (no WithUnsafe) still strips raw HTML and unrecognized tags like
// <gno-form>. gno-form is intentionally NOT loaded — forms are
// interactive UI and never permitted in foreign-controlled bytes. When
// CARD.md ships, gno-card joins the load list.
//
// Auto-heading-IDs are intentionally NOT enabled here (unlike the outer
// instance): heading anchors inside an opaque sandbox are low-value and
// would multiply cross-block ID collisions.
func buildInnerForeignMarkdown(imgValidator ImageValidatorFunc) goldmark.Markdown {
	m := goldmark.New(
		goldmark.WithParser(NewParser()),
		goldmark.WithExtensions(
			extension.Strikethrough,
			ExtTable,
			ExtFootnote,
			extension.TaskList,
		),
	)
	ExtForeign.Extend(m, imgValidator) // self — allows nested <gno-foreign>
	ExtColumns.Extend(m)
	ExtFrames.Extend(m)
	ExtAlerts.Extend(m)
	ExtDetails.Extend(m)
	ExtLinks.Extend(m)
	ExtIPFS.Extend(m)     // ipfs:// and ipfsRewrittenGateways URLs, via the carried context
	ExtMention.Extend(m)  // @user / g1… mentions (system-resolved, keep chrome)
	ExtIcons.Extend(m)    // allowlisted static glyphs, no link or script surface
	ExtEmphasis.Extend(m) // bound emphasis-parsing cost (yuin/goldmark#555)
	ExtLinkRefDefs.Extend(m)
	if imgValidator != nil {
		ExtImageValidator.Extend(m, imgValidator)
	}
	ExtLabelValue.Extend(m)
	return m
}

// ----- extension registration -----

type foreignExtension struct{}

// ExtForeign is the singleton Extender for `<gno-foreign>`. Pass
// the outer goldmark's image validator so the inner instance
// inherits it.
var ExtForeign = &foreignExtension{}

// Extend registers the foreign parser, AST transformer, and
// renderer on the given goldmark instance.
func (e *foreignExtension) Extend(m goldmark.Markdown, imgValidator ImageValidatorFunc) {
	m.Parser().AddOptions(
		parser.WithBlockParsers(
			util.Prioritized(&foreignParser{}, 500),
		),
		parser.WithASTTransformers(
			util.Prioritized(&foreignASTTransformer{}, 500),
		),
	)
	m.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(&foreignRendererHTML{imgValidator: imgValidator}, 500),
	))
}
