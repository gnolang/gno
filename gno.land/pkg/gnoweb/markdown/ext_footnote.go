// Package markdown — footnotes without goldmark's quadratic steps.
//
// goldmark's footnote extension walks the definition list for every
// `[^label]` reference, sorts it by insertion, and scans ahead from every
// `!x^`, so each costs n² for n of them. The first two reach the list through
// an unexported context key, so ExtFootnote replaces the inline parser and the
// transformer, wraps the block parser's Close, and keeps goldmark's nodes and
// renderer.
package markdown

import (
	"cmp"
	"slices"

	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// footnoteStateKey holds the page's *footnoteState from the first definition
// closed until the transformer runs.
var footnoteStateKey = parser.NewContextKey()

type footnoteState struct {
	list *ast.FootnoteList
	// byRef maps a label to its first definition in list order, the one
	// goldmark's linear search finds.
	byRef map[string]*ast.Footnote
	links []*ast.FootnoteLink // in parse order
}

// footnoteBlockParser is goldmark's footnote block parser with a Close that
// also indexes the definition by its label.
type footnoteBlockParser struct {
	parser.BlockParser
}

func (b footnoteBlockParser) Close(node gast.Node, reader text.Reader, pc parser.Context) {
	st, _ := pc.Get(footnoteStateKey).(*footnoteState)
	if st == nil {
		st = &footnoteState{list: ast.NewFootnoteList(), byRef: map[string]*ast.Footnote{}}
		pc.Set(footnoteStateKey, st)
		node.Parent().InsertBefore(node.Parent(), node, st.list)
	}
	node.Parent().RemoveChild(node.Parent(), node)
	st.list.AppendChild(st.list, node)
	fn := node.(*ast.Footnote)
	if _, ok := st.byRef[string(fn.Ref)]; !ok {
		st.byRef[string(fn.Ref)] = fn
	}
}

type footnoteParser struct{}

func (s footnoteParser) Trigger() []byte {
	return []byte{'!', '['}
}

func (s footnoteParser) Parse(parent gast.Node, block text.Reader, pc parser.Context) gast.Node {
	line, segment := block.PeekLine()
	pos := 1
	if len(line) > 0 && line[0] == '!' {
		// Only `![^` starts a reference: `!x^` would scan up to the next bracket.
		if len(line) < 2 || line[1] != '[' {
			return nil
		}
		pos++
	}
	if pos >= len(line) || line[pos] != '^' {
		return nil
	}
	pos++
	if pos >= len(line) {
		return nil
	}
	open := pos
	closure := util.FindClosure(line[pos:], '[', ']', false, false) //nolint:staticcheck // goldmark's own call, kept for identical labels
	if closure < 0 {
		return nil
	}
	closes := pos + closure
	value := line[open:closes]
	block.Advance(closes + 1)

	st, _ := pc.Get(footnoteStateKey).(*footnoteState)
	if st == nil {
		return nil
	}
	def := st.byRef[string(value)]
	if def == nil {
		return nil
	}
	if def.Index < 0 {
		st.list.Count++
		def.Index = st.list.Count
	}

	fnlink := ast.NewFootnoteLink(def.Index)
	st.links = append(st.links, fnlink)
	if line[0] == '!' {
		parent.AppendChild(parent, gast.NewTextSegment(text.NewSegment(segment.Start, segment.Start+1)))
	}
	return fnlink
}

type footnoteASTTransformer struct{}

func (a footnoteASTTransformer) Transform(node *gast.Document, reader text.Reader, pc parser.Context) {
	st, _ := pc.Get(footnoteStateKey).(*footnoteState)
	pc.Set(footnoteStateKey, nil)
	if st == nil {
		return
	}
	list := st.list

	counter := map[int]int{}
	for _, l := range st.links {
		counter[l.Index]++
	}
	refIndex := map[int]int{}
	for _, l := range st.links {
		l.RefCount = counter[l.Index]
		l.RefIndex = refIndex[l.Index]
		refIndex[l.Index]++
	}

	var kept []*ast.Footnote
	for c := list.FirstChild(); c != nil; c = c.NextSibling() {
		fn := c.(*ast.Footnote)
		if fn.Index < 0 {
			continue
		}
		kept = append(kept, fn)
		var container gast.Node = fn
		if last := fn.LastChild(); last != nil && gast.IsParagraph(last) {
			container = last
		}
		for i := range counter[fn.Index] {
			back := ast.NewFootnoteBacklink(fn.Index)
			back.RefCount = counter[fn.Index]
			back.RefIndex = i
			container.AppendChild(container, back)
		}
	}
	if list.Count <= 0 {
		list.Parent().RemoveChild(list.Parent(), list)
		return
	}
	// Indexes are distinct, so one sort gives the order goldmark's insertion
	// sort gives.
	slices.SortFunc(kept, func(x, y *ast.Footnote) int { return cmp.Compare(x.Index, y.Index) })
	list.RemoveChildren(list)
	for _, fn := range kept {
		list.AppendChild(list, fn)
	}
	node.AppendChild(node, list)
}

type footnoteExtension struct{}

// ExtFootnote renders PHP Markdown Extra footnotes as extension.Footnote does,
// except that `!x^label]` stays text and definitions nest at most
// MaxContainerDepth deep. It finds each reference's definition in a map and
// orders the definitions with one sort.
var ExtFootnote goldmark.Extender = footnoteExtension{}

func (footnoteExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		parser.WithBlockParsers(
			util.Prioritized(depthCappedParser{footnoteBlockParser{extension.NewFootnoteBlockParser()}}, 999),
		),
		parser.WithInlineParsers(
			util.Prioritized(footnoteParser{}, 101),
		),
		parser.WithASTTransformers(
			util.Prioritized(footnoteASTTransformer{}, 999),
		),
	)
	m.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(extension.NewFootnoteHTMLRenderer(), 500),
	))
}
