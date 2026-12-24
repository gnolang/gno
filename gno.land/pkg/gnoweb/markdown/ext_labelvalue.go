package markdown

import (
	"sort"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// lineIndexedReader finds a span's first line by binary search, where
// goldmark's block reader steps back one line at a time from the last line,
// and shows goldmark no line where a rejected link destination starts.
type lineIndexedReader struct {
	text.Reader
	lines *text.Segments
	// badDest is where a rejected inline link destination starts, or -1; see
	// badDestinationStart.
	badDest int
}

// PeekLine returns no line where a rejected destination starts, so goldmark's
// destination scan fails there instead of reading to the line's end.
func (r lineIndexedReader) PeekLine() ([]byte, text.Segment) {
	line, seg := r.Reader.PeekLine()
	if seg.Start == r.badDest {
		return nil, seg
	}
	return line, seg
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

// lineIndexedParser runs goldmark's link parser over a lineIndexedReader, and
// fences each label it holds open in the block, keeping them at
// maxOpenLinkLabels or fewer.
type lineIndexedParser struct {
	parser.InlineParser
}

// maxOpenLinkLabels is how many link labels a block may hold open at once.
// Each ']' makes goldmark walk everything after its label's '[', and copy it
// for a shortcut reference, and goldmark lets 999 labels nest, so a deep nest
// costs up to 999 times the page. CommonMark sets no limit; here a 33rd label
// turns the 32 open ones into text, as the end of their block would.
const maxOpenLinkLabels = 32

// labelFencesKey holds a fence for each label goldmark has open in the
// block, innermost last.
//
// When a ']' closes a link, goldmark walks back from the last delimiter to the
// label's bottom, the last delimiter when its '[' opened or the start of the
// paragraph when there was none, matching and then clearing the delimiters in
// between. A label holding a pending '*', '_' or '~' thus walks the paragraph
// before its '[', up to about 1000 times a block under ExtEmphasis. A fence is
// an inert delimiter, neither opener nor closer, pushed as each label opens:
// goldmark takes it as the bottom and stops at the label. No delimiter lies
// between the old bottom and the fence, so the same delimiters match.
var labelFencesKey = parser.NewContextKey()

func (p lineIndexedParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	r := lineIndexedReader{Reader: block, lines: parent.Lines(), badDest: badDestinationStart(block)}
	fences, _ := pc.Get(labelFencesKey).(*[]*parser.Delimiter)
	if fences == nil {
		fences = new([]*parser.Delimiter)
		pc.Set(labelFencesKey, fences)
	}
	switch line, _ := block.PeekLine(); {
	case line[0] == ']':
		n := p.InlineParser.Parse(parent, r, pc)
		if k := len(*fences); k > 0 { // goldmark has closed the innermost label
			pc.RemoveDelimiter((*fences)[k-1])
			*fences = (*fences)[:k-1]
		}
		return n
	case line[0] == '[' || line[0] == '!' && len(line) > 1 && line[1] == '[':
		if len(*fences) == maxOpenLinkLabels {
			p.CloseBlock(parent, block, pc)
		}
		fence := parser.NewDelimiter(false, false, 0, '[', nil)
		pc.PushDelimiter(fence)
		parent.AppendChild(parent, p.InlineParser.Parse(parent, r, pc))
		*fences = append(*fences, fence)
		return fence // goldmark appends it after the label, inside what a link takes as its text
	}
	return p.InlineParser.Parse(parent, r, pc)
}

// CloseBlock removes the fences the paragraph's end has not removed with
// every other delimiter, then forwards to the link parser, which turns
// unclosed brackets back into text.
func (p lineIndexedParser) CloseBlock(parent ast.Node, block text.Reader, pc parser.Context) {
	if fences, _ := pc.Get(labelFencesKey).(*[]*parser.Delimiter); fences != nil {
		for _, f := range *fences {
			if f.Parent() != nil {
				pc.RemoveDelimiter(f)
			}
		}
		*fences = (*fences)[:0]
	}
	if cb, ok := p.InlineParser.(parser.CloseBlocker); ok {
		cb.CloseBlock(parent, block, pc)
	}
}

// lineIndexedOption wraps goldmark's link parser, which reads labels through
// Value and destinations through PeekLine.
type lineIndexedOption struct{}

func (lineIndexedOption) SetParserOption(c *parser.Config) {
	for i, v := range c.InlineParsers {
		if v.Value == parser.NewLinkParser() {
			c.InlineParsers[i].Value = lineIndexedParser{v.Value.(parser.InlineParser)}
		}
	}
}

type labelValueExtension struct{}

// ExtLabelValue stops a link label read from walking every line of its
// paragraph, a rejected link destination from being read to the end of its
// line, a block from holding more than maxOpenLinkLabels labels open, and a
// link's ']' from walking the paragraph before its '['.
var ExtLabelValue = &labelValueExtension{}

func (*labelValueExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(lineIndexedOption{})
}
