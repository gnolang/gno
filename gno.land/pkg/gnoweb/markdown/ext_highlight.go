package markdown

import (
	"io"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/alecthomas/chroma/v2"
	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// pageHighlightBudget is how long one page may spend highlighting its code
// blocks, chroma's setup for each block included. Past it, the block being
// lexed ends in plain text and every later block renders unhighlighted.
const pageHighlightBudget = 100 * time.Millisecond

// maxHighlightedBlockBytes is the largest code block gnoweb highlights. The
// deadline stops lexing only: chroma still formats the rest of a cut block,
// one span per line, so a larger block renders unhighlighted.
const maxHighlightedBlockBytes = 64 << 10 // 64 KiB

// highlightSlots bounds the code blocks highlighted at once across every
// render, so parallel pages cannot each spend a budget on every CPU. A block
// finding no free slot renders unhighlighted.
var highlightSlots = make(chan struct{}, runtime.GOMAXPROCS(0))

// highlightLexers returns the fence tags gnoweb highlights. chroma times out
// each regexp match at 250 ms, and none of these lexers was measured to stall
// longer than one timed-out match between two tokens, so a block stops within
// about one match of the budget. Other lexers can take longer per token: two
// of yaml's rules time out on one shape, and a delegating lexer lexes its
// whole text before its first token. Built on first use, since building the
// go lexer compiles its rules.
var highlightLexers = sync.OnceValue(func() map[string]chroma.Lexer {
	goLexer := newGoLexer()
	m := map[string]chroma.Lexer{"go": goLexer, "golang": goLexer}
	for _, tag := range []string{"bash", "sh", "shell", "json", "toml", "text", "txt", "plaintext"} {
		m[tag] = lexers.Get(tag)
	}
	return m
})

// goRawString is the rule of chroma's go lexer that hands the body of a raw
// string to its Go template lexer, two of whose rules time out on one token.
const goRawString = "(`)([^`]*)(`)"

// newGoLexer returns chroma's go lexer with each raw string lexed as one
// string token.
func newGoLexer() chroma.Lexer {
	rules := lexers.Go.(*chroma.RegexLexer).MustRules().Clone()
	replaced := 0
	for _, state := range rules {
		for i, rule := range state {
			if rule.Pattern == goRawString {
				state[i] = chroma.Rule{Pattern: "`[^`]*`", Type: chroma.LiteralString}
				replaced++
			}
		}
	}
	if replaced == 0 {
		panic("chroma's go lexer has no raw string rule " + goRawString)
	}
	return chroma.MustNewLexer(lexers.Go.Config(), func() chroma.Rules { return rules })
}

// highlightLexer returns the lexer for a fence tag, or nil when gnoweb does
// not highlight it.
func highlightLexer(tag []byte) chroma.Lexer {
	return highlightLexers()[strings.ToLower(string(tag))]
}

// HighlightBudget is the highlighting time one page has left. A page renders
// sequentially, so it needs no lock.
type HighlightBudget struct {
	left time.Duration
}

// NewHighlightBudget returns a budget of pageHighlightBudget.
func NewHighlightBudget() *HighlightBudget {
	return &HighlightBudget{left: pageHighlightBudget}
}

var highlightBudgetKey = parser.NewContextKey()

// WithHighlightBudget returns pc with b as the budget of every document it
// parses, so several renders of one page share it. A document parsed without
// one gets a budget of its own.
func WithHighlightBudget(pc parser.Context, b *HighlightBudget) parser.Context {
	pc.Set(highlightBudgetKey, b)
	return pc
}

// highlightBudgetAttr names the document attribute holding its
// *HighlightBudget: a renderer sees the nodes, not the parser context.
const highlightBudgetAttr = "gnoweb-highlight-budget"

// highlightBudgetTransformer hands the parse's budget to the document. Every
// extension rendering through a highlighter registers it.
type highlightBudgetTransformer struct{}

func (highlightBudgetTransformer) Transform(doc *ast.Document, _ text.Reader, pc parser.Context) {
	b, _ := pc.Get(highlightBudgetKey).(*HighlightBudget)
	if b == nil {
		b = NewHighlightBudget()
	}
	doc.SetAttributeString(highlightBudgetAttr, b)
}

// highlighter formats code blocks through chroma under their page's budget.
type highlighter struct {
	formatter *chromahtml.Formatter
	style     *chroma.Style
}

// tryHighlight writes the code of block n lexed by lexer and reports true, or
// writes nothing and reports false when the block is over
// maxHighlightedBlockBytes, its page has no budget left or every slot is
// taken. The block's own time, setup included, is charged to the page.
func (h highlighter) tryHighlight(w io.Writer, n ast.Node, source []byte, lexer chroma.Lexer) bool {
	lines := n.Lines()
	size := 0
	for i := range lines.Len() {
		line := lines.At(i)
		size += line.Len()
	}
	v, _ := n.OwnerDocument().AttributeString(highlightBudgetAttr)
	budget := v.(*HighlightBudget)
	if budget.left <= 0 || size > maxHighlightedBlockBytes {
		return false
	}
	select {
	case highlightSlots <- struct{}{}:
	default:
		return false
	}
	defer func() { <-highlightSlots }()

	start := time.Now()
	defer func() { budget.left -= time.Since(start) }()
	// Coalesce merges adjacent tokens of one type, as goldmark-highlighting
	// did, so the spans match its markup.
	iterator, err := chroma.Coalesce(deadlineLexer{lexer, start.Add(budget.left)}).Tokenise(nil, string(lines.Value(source)))
	if err != nil {
		return false
	}
	// Format fails only on a standalone document, which formatter never writes.
	_ = h.formatter.Format(w, h.style, iterator)
	return true
}

// lineEndings turns \r\n and \r into \n, as chroma does before lexing.
var lineEndings = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// deadlineLexer stops its lexer at deadline: the first token asked for past it
// is the rest of the text, unlexed, and the next is EOF. A token chroma is
// lexing when the deadline passes still completes.
type deadlineLexer struct {
	chroma.Lexer
	deadline time.Time
}

func (l deadlineLexer) Tokenise(options *chroma.TokeniseOptions, code string) (chroma.Iterator, error) {
	next, err := l.Lexer.Tokenise(options, code)
	if err != nil {
		return nil, err
	}
	lexed := 0
	return func() chroma.Token {
		if next == nil {
			return chroma.EOF
		}
		if time.Now().After(l.deadline) {
			next = nil
			// chroma lexes code as runes, an invalid byte becoming U+FFFD,
			// with its line endings turned into \n, so the rest starts at
			// byte lexed of code converted the same way.
			lexedCode := string([]rune(lineEndings.Replace(code)))
			if lexed < len(lexedCode) {
				return chroma.Token{Type: chroma.Text, Value: lexedCode[lexed:]}
			}
			return chroma.EOF
		}
		token := next()
		if token == chroma.EOF {
			next = nil
		}
		lexed += len(token.Value)
		return token
	}, nil
}

// ExtHighlight returns a Goldmark extension that highlights the fenced code
// blocks whose tag is in highlightLexers under their page's budget, in the
// markup goldmark-highlighting emits for the same formatter and style. Every
// other block renders as goldmark-highlighting renders a block it does not
// lex. Attributes after the tag, such as hl_lines, are ignored.
func ExtHighlight(formatter *chromahtml.Formatter, style *chroma.Style) goldmark.Extender {
	return &highlightExtension{highlighter{formatter: formatter, style: style}}
}

type highlightExtension struct {
	highlighter
}

func (e *highlightExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithASTTransformers(util.Prioritized(highlightBudgetTransformer{}, 1000)))
	m.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(&highlightRenderer{Config: html.NewConfig(), highlighter: e.highlighter}, 200),
	))
}

// highlightRenderer embeds html.Config so the goldmark options, such as
// XHTML or a custom writer, reach the unhighlighted blocks.
type highlightRenderer struct {
	html.Config
	highlighter
}

func (r *highlightRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindFencedCodeBlock, r.render)
}

func (r *highlightRenderer) render(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.FencedCodeBlock)
	language := n.Language(source)
	if lexer := highlightLexer(language); lexer != nil && r.tryHighlight(w, n, source, lexer) {
		return ast.WalkContinue, nil
	}

	_, _ = w.WriteString("<pre><code")
	if language != nil {
		_, _ = w.WriteString(` class="language-`)
		r.Writer.Write(w, language)
		_ = w.WriteByte('"')
	}
	_ = w.WriteByte('>')
	lines := n.Lines()
	for i := range lines.Len() {
		line := lines.At(i)
		r.Writer.RawWrite(w, line.Value(source))
	}
	_, _ = w.WriteString("</code></pre>\n")
	return ast.WalkContinue, nil
}
