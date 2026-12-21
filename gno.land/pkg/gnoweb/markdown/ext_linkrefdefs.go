package markdown

import (
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// linkRefDefWindow is how many lines of a paragraph goldmark's link reference
// definition transform reads per call, twice as many where a call finds fewer
// than two definitions. A call costs its definitions times its lines.
const linkRefDefWindow = 256

// linkRefDefRestKey holds the paragraph text left after the definitions,
// between linkRefDefWindows and linkRefDefRestore.
var linkRefDefRestKey = parser.NewContextKey()

type linkRefDefRest struct {
	node  *ast.Paragraph
	lines text.Segments
}

// linkRefDefWindows runs goldmark's transform over a long paragraph one window
// of lines at a time, so the definitions cost linear time in the paragraph.
//
// A definition can run past a window's edge, and so can the text that stops
// the definitions, so each window but the last drops its last definition and
// the next window starts where that definition starts, partway into a line
// when a title closed the one before it there. A definition longer than a
// window can still be cut, and the definitions after it shown as text.
type linkRefDefWindows struct{}

func (linkRefDefWindows) Transform(node *ast.Paragraph, reader text.Reader, pc parser.Context) {
	lines := node.Lines()
	n := lines.Len()
	if n <= linkRefDefWindow {
		return
	}
	parent := node.Parent()
	rest := linkRefDefRest{node: node}
	// The window starts at first, which is line i or the part of it from a
	// definition's `[` on.
	first, i := lines.At(0), 0
	size := linkRefDefWindow
	for {
		end := min(i+size, n)
		window := ast.NewParagraph()
		window.Lines().Append(first)
		window.Lines().AppendAll(lines.Sliced(i+1, end))
		window.SetBlankPreviousLines(first.Start == lines.At(0).Start && node.HasBlankPreviousLines())
		before := node.PreviousSibling()
		parent.InsertBefore(parent, node, window)
		held := &heldRefs{Context: pc}
		parser.LinkReferenceParagraphTransformer.Transform(window, reader, held)
		// goldmark can keep lines between definitions, so the text left is
		// whatever the window still holds, wherever the definitions stopped.
		var left []text.Segment
		stop := ast.Node(node)
		if window.Parent() != nil {
			stop = window
			left = window.Lines().Sliced(0, window.Lines().Len())
		}
		var defs []ast.Node
		for d := nextSibling(parent, before); d != stop; d = d.NextSibling() {
			defs = append(defs, d)
		}
		if stop == window {
			parent.RemoveChild(parent, window)
		}
		switch {
		case end == n || len(defs) < 2 && size > linkRefDefWindow:
			// Nothing past the window, or one definition at most even in a
			// window twice the size: the definitions stop here.
			held.commit(len(defs))
			rest.lines.AppendAll(left)
			rest.lines.AppendAll(lines.Sliced(end, n))
		case len(defs) < 2:
			// The window can end inside its second definition: read it again
			// at twice the size.
			for _, d := range defs {
				parent.RemoveChild(parent, d)
			}
			size = 2 * linkRefDefWindow
			continue
		default:
			// The last definition, or the text after it that stopped the
			// definitions, can run past the window's edge: the next window
			// starts where the last definition starts.
			last := defs[len(defs)-1]
			parent.RemoveChild(parent, last)
			held.commit(len(defs) - 1)
			start := last.Lines().At(0).Start
			for _, seg := range left {
				if seg.Start < start {
					rest.lines.Append(seg)
				}
			}
			for i+1 < n && lines.At(i+1).Start <= start {
				i++
			}
			first = text.NewSegmentPadding(start, lines.At(i).Stop, lines.At(i).Padding)
			size = linkRefDefWindow
			continue
		}
		break
	}
	if rest.lines.Len() == 0 {
		parent.RemoveChild(parent, node)
		return
	}
	// goldmark's own transform runs next and would parse the rest again in one
	// call, so it gets an empty line and linkRefDefRestore puts the rest back.
	pc.Set(linkRefDefRestKey, rest)
	start := rest.lines.At(0).Start
	node.SetLines(text.NewSegments())
	node.Lines().Append(text.NewSegment(start, start))
}

// nextSibling returns the child of parent after n, or its first child when n
// is nil.
func nextSibling(parent, n ast.Node) ast.Node {
	if n == nil {
		return parent.FirstChild()
	}
	return n.NextSibling()
}

// heldRefs keeps the references a window's transform adds until the window's
// definitions are known not to run past its edge.
type heldRefs struct {
	parser.Context
	refs []parser.Reference
}

func (h *heldRefs) AddReference(ref parser.Reference) {
	h.refs = append(h.refs, ref)
}

// commit adds the first k references held, one per definition in order.
func (h *heldRefs) commit(k int) {
	for _, ref := range h.refs[:k] {
		h.Context.AddReference(ref)
	}
}

// linkRefDefRestore gives a paragraph back the text linkRefDefWindows set
// aside, before any later transform such as the table one reads it.
type linkRefDefRestore struct{}

func (linkRefDefRestore) Transform(node *ast.Paragraph, _ text.Reader, pc parser.Context) {
	rest, ok := pc.Get(linkRefDefRestKey).(linkRefDefRest)
	if !ok || rest.node != node {
		return
	}
	pc.Set(linkRefDefRestKey, nil)
	node.SetLines(&rest.lines)
}

type linkRefDefExtension struct{}

// ExtLinkRefDefs bounds goldmark's link reference definition transform. It
// must be registered on every goldmark instance that parses untrusted markdown.
var ExtLinkRefDefs goldmark.Extender = linkRefDefExtension{}

// Extend registers the two transforms around goldmark's own, which runs at
// priority 100: lower numbers run first.
func (linkRefDefExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithParagraphTransformers(
		util.Prioritized(linkRefDefWindows{}, 99),
		util.Prioritized(linkRefDefRestore{}, 101),
	))
}
