package markdown

import (
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/markdown/fenceguard"
	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// MaxContainerDepth caps how deep blockquotes, lists and footnote definitions
// nest. goldmark rescans a line up to the marker at every level it opens, so N
// markers on one line cost N squared. The cap holds per parse: a <gno-foreign>
// body is parsed by its own instance and counts again from zero.
const MaxContainerDepth = 32

// containerDepth returns how many blockquotes, lists and footnote definitions
// enclose a block opened under parent.
func containerDepth(parent ast.Node) int {
	depth := 0
	for n := parent; n != nil; n = n.Parent() {
		switch n.Kind() {
		case ast.KindBlockquote, ast.KindList, east.KindFootnote:
			depth++
		}
	}
	return depth
}

// depthCappedParser opens what its parser opens until MaxContainerDepth, then
// refuses, so the line falls through to the parsers goldmark tries next.
type depthCappedParser struct{ parser.BlockParser }

func (p depthCappedParser) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, pos := reader.Position()
	// The parser runs first: goldmark's list parser clears a flag on the
	// context that a refusal must clear too.
	node, state := p.BlockParser.Open(parent, reader, pc)
	if node == nil || containerDepth(parent) < MaxContainerDepth {
		return node, state
	}
	reader.SetPosition(line, pos)
	return nil, parser.NoChildren
}

// NewParser returns goldmark's default parser with its blockquote and list
// parsers capped at MaxContainerDepth and its fenced-code parser guarded by
// fenceguard.
func NewParser() parser.Parser {
	bps := fenceguard.DefaultBlockParsers()
	for i, v := range bps {
		if v.Value == parser.NewBlockquoteParser() || v.Value == parser.NewListParser() {
			bps[i].Value = depthCappedParser{v.Value.(parser.BlockParser)}
		}
	}
	return parser.NewParser(
		parser.WithBlockParsers(bps...),
		parser.WithInlineParsers(parser.DefaultInlineParsers()...),
		parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
	)
}
