package markdown

import (
	"github.com/alecthomas/chroma/v2"
	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"
)

// plainLexer formats an indented block, and a fenced one whose tag gnoweb
// does not highlight.
var plainLexer = lexers.Fallback

// ExtCodeExpand returns a Goldmark extension that renders fenced and indented
// code blocks as collapsible <details class="b-doc-example"> disclosures with
// Chroma applied to the code content, under the page's HighlightBudget like
// ExtHighlight: a fence tagged in highlightLexers is syntax-coloured, any other
// block formatted as plain text. The formatter and style are injected by the
// caller.
func ExtCodeExpand(formatter *chromahtml.Formatter, style *chroma.Style) goldmark.Extender {
	return &codeExpandExtension{highlighter{formatter: formatter, style: style}}
}

type codeExpandExtension struct {
	highlighter
}

func (e *codeExpandExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithASTTransformers(util.Prioritized(highlightBudgetTransformer{}, 1000)))
	m.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(&codeExpandRenderer{e.highlighter}, 0),
	))
}

type codeExpandRenderer struct {
	highlighter
}

func (r *codeExpandRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindFencedCodeBlock, r.render)
	reg.Register(ast.KindCodeBlock, r.render)
}

func (r *codeExpandRenderer) render(w util.BufWriter, source []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}

	lexer := plainLexer
	if block, ok := n.(*ast.FencedCodeBlock); ok {
		if tagged := highlightLexer(block.Language(source)); tagged != nil {
			lexer = tagged
		}
	}

	w.WriteString(`<details class="b-doc-example"><summary>Example</summary>`)
	if !r.tryHighlight(w, n, source, lexer) {
		w.WriteString(`<pre><code>`)
		w.Write(util.EscapeHTML(n.Lines().Value(source)))
		w.WriteString(`</code></pre>`)
	}
	w.WriteString(`</details>`)

	return ast.WalkSkipChildren, nil
}
