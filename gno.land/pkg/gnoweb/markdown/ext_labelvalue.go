package markdown

import (
	"sort"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// lineIndexedReader finds a span's first line by binary search, where
// goldmark's block reader steps back one line at a time from the last line.
type lineIndexedReader struct {
	text.Reader
	lines *text.Segments
}

// Value returns what goldmark's blockReader.Value returns, padding included.
func (r lineIndexedReader) Value(seg text.Segment) []byte {
	n := r.lines.Len()
	line := sort.Search(n, func(i int) bool { return r.lines.At(i).Start > seg.Start }) - 1
	source := r.Source()
	ret := make([]byte, 0, seg.Stop-seg.Start+1)
	i := seg.Start
	for ; line < n; line++ {
		s := r.lines.At(line)
		if i < 0 {
			i = s.Start
		}
		ret = s.ConcatPadding(ret)
		if end := min(seg.Stop, s.Stop); i < end {
			ret = append(ret, source[i:end]...)
		}
		i = -1
		if s.Stop > seg.Stop {
			break
		}
	}
	return ret
}

// lineIndexedParser runs an inline parser over a lineIndexedReader.
type lineIndexedParser struct {
	parser.InlineParser
}

func (p lineIndexedParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	return p.InlineParser.Parse(parent, lineIndexedReader{Reader: block, lines: parent.Lines()}, pc)
}

// CloseBlock forwards to the link parser, which turns unclosed brackets
// back into text.
func (p lineIndexedParser) CloseBlock(parent ast.Node, block text.Reader, pc parser.Context) {
	if cb, ok := p.InlineParser.(parser.CloseBlocker); ok {
		cb.CloseBlock(parent, block, pc)
	}
}

// lineIndexedOption wraps goldmark's link parser, which reads labels through Value.
type lineIndexedOption struct{}

func (lineIndexedOption) SetParserOption(c *parser.Config) {
	for i, v := range c.InlineParsers {
		if v.Value == parser.NewLinkParser() {
			c.InlineParsers[i].Value = lineIndexedParser{v.Value.(parser.InlineParser)}
		}
	}
}

type labelValueExtension struct{}

// ExtLabelValue stops a link label read from walking every line of its paragraph.
var ExtLabelValue = &labelValueExtension{}

func (*labelValueExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(lineIndexedOption{})
}
