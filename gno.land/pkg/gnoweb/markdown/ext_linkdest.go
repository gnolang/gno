package markdown

import (
	"bytes"

	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// maxLinkDestinationParens is how deep parentheses may nest in a link
// destination written without <>. CommonMark lets a parser cap it; cmark
// caps it at 32.
const maxLinkDestinationParens = 32

// badDestinationStart returns where an inline link's destination starts when
// block is at "](" and the destination is rejected, and -1 otherwise. A <>
// destination is rejected when an unescaped '<' or the line's end comes
// before its '>', as CommonMark says; a bare one when its parentheses nest
// deeper than maxLinkDestinationParens, a cap CommonMark lets a parser set.
// It moves past "](" and spaces as goldmark's link parser does, then puts
// block back.
//
// goldmark reads a <> destination to its first '>' and a bare one to its
// first space or unmatched ')', so each unclosed link on a line reads the
// rest of that line. Rejecting these ends each read within the next such
// link, or the 33rd after it.
func badDestinationStart(block text.Reader) int {
	if line, _ := block.PeekLine(); !bytes.HasPrefix(line, []byte("](")) {
		return -1
	}
	l, pos := block.Position()
	defer block.SetPosition(l, pos)
	block.Advance(2)
	block.SkipSpaces()
	line, seg := block.PeekLine()
	if len(line) > 0 && line[0] == '<' {
		for i := 1; i < len(line); i++ {
			switch {
			case util.IsEscapedPunctuation(line, i):
				i++
			case line[i] == '>':
				return -1
			case line[i] == '<':
				return seg.Start
			}
		}
		return seg.Start // goldmark finds no '>' either
	}
	opened := 0
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case util.IsEscapedPunctuation(line, i):
			i++
		case c == '(':
			if opened++; opened > maxLinkDestinationParens {
				return seg.Start
			}
		case c == ')':
			if opened--; opened < 0 {
				return -1
			}
		case util.IsSpace(c):
			return -1
		}
	}
	return -1
}
