// Package markdown — doc comment heading IDs.
//
// gnovm/pkg/doc renders a doc comment through go/doc, which writes a heading
// as `### Title {#hdr-Title}`. goldmark's parser.WithAttribute reads that
// suffix by trying parser.ParseAttributes from every unescaped '{' of the
// heading's line until one parses to the end of the line, keeping nothing
// between tries. A nested value `{a={...}}` is a block of its own, so on a
// line of n `{a=` every try parses again each block to its right: n²/2 steps.
// ExtDocHeadingIDs reads the suffix alone.
package markdown

import (
	"bytes"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// ExtDocHeadingIDs gives an ATX heading whose line ends in `{#id}` that id, in
// time linear in the line. goldmark's parser.WithAttribute reads that block
// and no other from such a line, since a block opening earlier would need a
// '}' of its own after the line's last one. So the heading is the one
// goldmark would produce. Any other attribute block, and a setext heading's,
// stays text. go/doc writes such a block only in a code block right after a
// list, which goldmark reads inside the list's last item. go/doc puts a code
// block there only when it repairs a misindented comment: a line opening with
// '}' that it joins to the item, followed by an indented line, or an
// unindented line ending in '{' or '\' that it opens the code block at.
//
// The extension's ATX heading parser opens every ATX heading ahead of
// goldmark's and takes no parser option. So with parser.WithAttribute only
// setext headings read attribute blocks again, and with
// parser.WithAutoHeadingID an ATX heading with no `{#id}` suffix gets no ID
// while a setext heading still does: an instance that needs those IDs, as
// the realm renderer does, cannot take this extension.
var ExtDocHeadingIDs goldmark.Extender = docHeadingIDs{}

type docHeadingIDs struct{}

func (docHeadingIDs) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithBlockParsers(
		util.Prioritized(atxHeadingID{parser.NewATXHeadingParser()}, 599), // goldmark's is 600
	))
}

// atxHeadingID is goldmark's ATX heading parser, reading the `{#id}` suffix.
type atxHeadingID struct{ parser.BlockParser }

// Open reads the `{#id}` suffix, then trims the closing '#' sequence, in
// goldmark's order: `# a {#b} #` keeps `{#b}` as text, and `# a # {#b}` is the
// heading `a`.
func (p atxHeadingID) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	node, state := p.BlockParser.Open(parent, reader, pc)
	if node == nil || node.Lines().Len() == 0 { // an empty heading has no line
		return node, state
	}
	// A line ending in '}' has no closing sequence for goldmark to trim. So
	// where the line the parser kept reaches the end of its source line, it is
	// the line goldmark reads the suffix from; where it stops short, there is
	// no suffix.
	source := reader.Source()
	hl := node.Lines().At(0)
	if !onlySpacesFollow(hl, source) {
		return node, state
	}
	id, open := trailingID(hl.Value(source))
	if open < 0 {
		return node, state
	}
	node.SetAttributeString("id", id)
	hl.Stop = hl.Start + open
	trimClosingSequence(node, hl.TrimRightSpace(source), source)
	return node, state
}

// onlySpacesFollow reports whether the rest of seg's source line is blank.
func onlySpacesFollow(seg text.Segment, source []byte) bool {
	rest := source[seg.Stop:]
	if i := bytes.IndexByte(rest, '\n'); i >= 0 {
		rest = rest[:i]
	}
	return util.IsBlank(rest)
}

// trailingID returns the id of the `{#id}` that ends line and the offset of
// its '{', or -1 where line ends in no `{#id}` goldmark reads as one.
func trailingID(line []byte) ([]byte, int) {
	if len(line) == 0 || line[len(line)-1] != '}' {
		return nil, -1
	}
	open := bytes.LastIndex(line, []byte("{#"))
	if open < 0 {
		return nil, -1
	}
	id := line[open+2 : len(line)-1]
	for _, c := range id { // the bytes goldmark's parser.ParseAttributes takes in an id
		if util.IsSpace(c) || (util.IsPunct(c) && c != '_' && c != '-' && c != ':' && c != '.') {
			return nil, -1
		}
	}
	// goldmark stops reading the line at a text.EOF byte, and skips a '{'
	// that an odd run of backslashes escapes.
	if bytes.IndexByte(line[:open], text.EOF) >= 0 || isEscaped(line, open) {
		return nil, -1
	}
	return id, open
}

// trimClosingSequence is the closing '#' sequence step of goldmark's
// atxHeadingParser.Open, run on hl, the line left once the suffix is cut off.
func trimClosingSequence(node ast.Node, hl text.Segment, source []byte) {
	line := hl.Value(source)
	stop := len(line)
	if stop > 0 {
		i := stop - 1
		for ; line[i] == '#' && i > 0; i-- {
		}
		if i == 0 && line[0] == '#' { // empty headings like '### ###'
			node.Lines().Clear()
			return
		}
		if i != stop-1 && util.IsSpace(line[i]) {
			stop = i
			stop -= util.TrimRightSpaceLength(line[0:stop])
		}
	}
	hl.Stop = hl.Start + stop
	node.Lines().Set(0, hl)
}
